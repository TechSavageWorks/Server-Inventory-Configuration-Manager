//go:build drivetoolkit

package main

// The Drive Toolkit window (rule 440): Move Windows and Extend a drive, drawn
// by the native toolkit. It asks mvEngine for everything, so tests run it
// without Windows.

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/screens"
)

const (
	mvPagePick = iota
	mvPageReview
	mvPageCopy
	mvPageStart
	mvPageMoved // the first start from the new drive
)

// The window's tabs.
const (
	mvTabMove = iota
	mvTabParts
	mvTabHealth
	mvTabSpace
	mvTabFiles
	mvTabLive
)

type mvScreen struct {
	ui.Box
	eng  mvEngine
	grow screens.API
	// Post runs f on the window's thread; Relay lays the window out again.
	Post  func(func())
	Relay func()
	Ctx   func() *ui.Ctx

	facts    *mvFacts
	reading  bool
	readErr  string
	tab      int
	page     int
	chosen   int // the picked drive's number, -1 for none
	plan     mvPlan
	size     int // how much C: gets: mvSizeAll, mvSizeSame or mvSizeTyped
	typed    *ui.TextField
	sizeErr  string
	agreed   bool
	st       mvStatus
	started  bool // the copy's status is being followed
	moved    *mvMoved
	settling bool
	notes    []string
	say      string
	sayTone  ui.Tone
	keep     int
	leaving  bool
	target   mvDisk // the drive with the copy, on the last page
	catchErr string
	half     bool // that copy was not finished yet
	stay     bool // finish it without starting from it
	whole    bool // compare everything, not only what may have changed
	held     bool // a warning kept the computer on after a catch-up
	halting  bool // the copy was told to stop
	ended    mvEnded
	shift    shScreen
	space    spScreen
	part     ptScreen
	files    flScreen
	live     acScreen
	shell    *mvShell

	head    *ui.Box
	look    *ui.IconButton
	tabs    *ui.SegSwitch
	refresh *ui.Button
	strip   *ui.Box // work that another page shows
	stripes []mvStripe
	stepper *ui.Stepper
	content *ui.Box
	scroll  *ui.Scroll
	foot    *ui.Box
	bar     *mvBar
	pct     *ui.Label
	amount  *ui.Label
}

// mvRest waits before the window asks again how work is going.
var mvRest = time.Sleep

func newMoveScreen(eng mvEngine, grow screens.API) *mvScreen {
	s := &mvScreen{eng: eng, grow: grow, chosen: -1, keep: -1}
	s.part.do, s.live.disk = ptPick, -1
	s.Post, s.Relay = func(f func()) { f() }, func() {}
	s.Axis = ui.AxisColumn
	s.StyleFn = func(x *ui.Ctx) ui.Style { return ui.Style{Background: x.Theme.BgToken} }
	s.typed = ui.NewTextField("Size in GB", func(string) { s.resize(); s.render() })
	s.tabs = ui.NewSegSwitch([]string{"Move Windows", "Partitions", "Drive health", "Space", "Organize", "Activity"}, func(i int) {
		s.tab, s.say = i, ""
		if h := &s.space; i == mvTabSpace && !h.clean.Cleaning && (len(h.volumes) == 0 || h.x == nil && !h.scan.Running) {
			s.openSpace(false, false)
		}
		if i == mvTabFiles {
			s.openFiles()
		}
		s.render()
	})
	s.refresh = ui.SecondaryButton("Refresh", "refresh", func() {
		if s.tab == mvTabSpace {
			s.openSpace(true, true)
			s.render()
			return
		}
		if s.tab == mvTabFiles {
			s.files.st, s.files.links.spotFor = flStatus{}, ""
			s.lookFiles()
			return
		}
		s.read()
	})
	head := ui.HBox(12, s.tabs, ui.Spacer(), s.refresh)
	head.Style.Padding = ui.Sym(12, 20)
	head.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineToken, BorderW: 1, BorderSides: ui.Sides(false, false, true, false), Padding: ui.Sym(12, 20)}
	}
	s.head = head
	s.stepper = ui.NewStepper("Choose the new drive", "Review", "Copy", "Start from it")
	s.stepper.OnPick = s.goStep
	s.content = ui.VBox(14)
	s.content.Style.Padding = ui.Insets{Top: 16, Right: 20, Bottom: 20, Left: 20}
	s.scroll = ui.NewScroll(s.content)
	s.scroll.Base().Grow = 1
	s.scroll.Base().Shrink = true
	s.foot = ui.HBox(8)
	s.foot.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineToken, BorderW: 1, BorderSides: ui.Sides(true, false, false, false), Padding: ui.Sym(12, 20)}
	}
	s.strip = ui.VBox(8)
	s.strip.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineToken, BorderW: 1, BorderSides: ui.Sides(false, false, true, false), Padding: ui.Sym(10, 20)}
	}
	s.Children = []ui.Widget{head, s.strip, s.scroll, s.foot}
	return s
}

// Start opens the page that waits for something, and finishes the first start
// on the new drive. No drive is read until a button is pressed (rule 461).
func (s *mvScreen) Start() {
	first := s.shell.First - 1
	if s.shell.Limited {
		if first < 0 {
			first = mvTabSpace // what works without administrator rights
		}
		if s.shell.Pending > 0 {
			first = s.shell.Pending - 1
		}
		if first == s.tab {
			s.render()
		} else {
			s.tabs.Pick(first)
		}
		return
	}
	defer func() {
		if first > mvTabMove && s.tab == mvTabMove && s.moved == nil {
			s.tabs.Pick(first)
		}
	}()
	if s.shift.left, s.shift.leftErr = s.eng.Shifting(); s.shift.left != nil || s.shift.leftErr != nil {
		s.tab = mvTabParts // a partition waits to be finished
	}
	if s.moved = s.eng.Moved(); s.moved != nil && !s.moved.Finished {
		s.page, s.settling = mvPageMoved, true
		go func() {
			notes, err := s.eng.Settle()
			s.Post(func() {
				s.settling, s.notes = false, notes
				if err != nil {
					s.tell(err.Error(), ui.ToneBad)
				}
				s.render()
			})
		}()
	}
	s.render()
}

func (s *mvScreen) tell(text string, tone ui.Tone) { s.say, s.sayTone = text, tone }

func (s *mvScreen) read() {
	if s.reading || s.busy() || s.shell.Limited {
		return
	}
	s.reading, s.readErr, s.say = true, "", ""
	s.render()
	old := s.facts
	go func() {
		// Nothing can be started while s.reading is set, so what is shown
		// early is only looked at.
		facts, err := s.eng.Look(old != nil, func(sofar mvFacts) {
			s.Post(func() {
				if s.reading {
					lkKeep(old, &sofar)
					s.facts = &sofar
					s.render()
				}
			})
		})
		s.Post(func() {
			s.reading = false
			if err != nil {
				s.readErr, s.facts = err.Error(), old
			} else {
				s.facts = &facts
				if d := facts.disk(s.chosen); d == nil || d.Block != "" {
					s.chosen = -1
				}
				if s.chosen < 0 { // the drive with an earlier copy is the likely one
					for _, d := range facts.Disks {
						if s.earlier(d.Number) != nil {
							s.chosen = d.Number
							break
						}
					}
				}
				if s.page == mvPageReview {
					s.review()
				}
				if s.page == mvPageStart {
					s.findTarget()
				}
			}
			s.render()
		})
	}()
}

func (s *mvScreen) busy() bool {
	return s.st.Running || s.shift.st.Running || s.part.st.Running || s.space.clean.Cleaning || s.files.st.changing()
}

func (s *mvScreen) review() {
	plan, err := mvMakePlan(*s.facts, s.chosen, 0)
	s.agreed = false
	if err != nil {
		s.page = mvPagePick
		s.tell(err.Error(), ui.ToneBad)
		return
	}
	s.plan, s.page = plan, mvPageReview
	s.resize()
}

const (
	mvSizeAll = iota
	mvSizeSame
	mvSizeTyped
)

// resize plans again with the size chosen for C:.
func (s *mvScreen) resize() {
	want := int64(0)
	s.sizeErr = ""
	low, high := (s.plan.Least+growGiB-1)/growGiB, s.plan.Most/growGiB
	switch s.size {
	case mvSizeSame:
		want = s.plan.Least
	case mvSizeTyped:
		gb, err := strconv.ParseInt(strings.TrimSpace(s.typed.Value), 10, 64)
		if err != nil || gb < low || gb > high {
			s.sizeErr = fmt.Sprintf("Type a whole number from %d to %d.", low, high)
			return
		}
		want = gb * growGiB
	}
	plan, err := mvMakePlan(*s.facts, s.chosen, want)
	if err != nil {
		s.sizeErr = err.Error()
		return
	}
	s.plan = plan
}

// sizeCard asks how much of the new drive C: gets.
func (s *mvScreen) sizeCard() ui.Widget {
	p := s.plan
	pick := ui.NewChoiceGrid(
		&ui.Choice{Title: "All of it", Desc: fmt.Sprintf("%s: gets %s.", p.Letter, vmFormatBytes(p.Most))},
		&ui.Choice{Title: "Same size as now", Desc: fmt.Sprintf("%s: stays at %s. The rest stays free for another partition.", p.Letter, vmFormatBytes(p.Least))},
		&ui.Choice{Title: "Another size", Desc: fmt.Sprintf("Type the size of %s:. The rest stays free for another partition.", p.Letter)})
	pick.Cols, pick.Selected = 3, s.size
	pick.OnPick = func(i int) {
		s.size = i
		if i == mvSizeTyped && s.typed.Value == "" {
			gb := 2 * (p.Least + growGiB - 1) / growGiB
			if most := p.Most / growGiB; gb > most {
				gb = most
			}
			s.typed.SetValue(fmt.Sprint(gb))
		}
		s.resize()
		s.render()
	}
	card := mvCard(mvText("How much of the new drive should "+p.Letter+": get?", 13, ui.WeightSemibold, ui.ToneText), pick)
	if s.size == mvSizeTyped {
		s.typed.Invalid = s.sizeErr != ""
		s.typed.MinW, s.typed.MaxW = 120, 120
		note, tone := fmt.Sprintf("GB. From %d to %d.", (p.Least+growGiB-1)/growGiB, p.Most/growGiB), ui.ToneMuted
		if s.sizeErr != "" {
			note, tone = "GB. "+s.sizeErr, ui.ToneBad
		}
		hint := mvText(note, 12.5, ui.WeightNormal, tone)
		hint.Grow, hint.Shrink = 1, true
		card.Children = append(card.Children, ui.HBox(10, s.typed, hint))
	}
	return card
}

func (s *mvScreen) copyNow() {
	if !s.agreed || s.reading || s.busy() || s.sizeErr != "" {
		return
	}
	s.eng.StopScan() // the copy needs the drive
	if err := s.eng.Start(s.plan); err != nil {
		s.tell(err.Error(), ui.ToneBad)
		s.render()
		return
	}
	s.page, s.say = mvPageCopy, ""
	s.st = mvStatus{Running: true}
	s.follow()
	s.render()
}

// follow shows the copy's progress until it ends.
func (s *mvScreen) follow() {
	if s.started {
		return
	}
	s.started = true
	go func() {
		for {
			mvRest(400 * time.Millisecond)
			st := s.eng.Status()
			s.Post(func() { s.progress(st) })
			if !st.Running {
				return
			}
		}
	}()
}

func (s *mvScreen) progress(st mvStatus) {
	was := s.st
	s.st = st
	if !st.Running {
		s.started, s.halting = false, false
		if st.Done && !(st.Catching && s.stay) {
			if s.tab != mvTabMove {
				s.tabs.Pick(mvTabMove) // it asks how to go on, or restarts
			}
		} else {
			s.ends(mvTabMove, vmNonEmpty(mvIf(st.Catching, "Catch up"), "The copy of Windows"), st.Error, st.Canceled)
		}
		if st.Catching {
			s.caughtUp(st)
			return
		}
		if st.Done {
			s.target, s.catchErr = s.plan.Target, ""
			s.page, s.keep, s.half, s.stay, s.held = mvPageStart, 1, false, false, false
		}
		s.render()
		return
	}
	if s.tab != mvTabMove {
		s.stripNumbers()
		return
	}
	if was.Step != st.Step || was.Total != st.Total || was.Stalls != st.Stalls || s.bar == nil {
		s.render()
		return
	}
	s.numbers()
	s.Relay()
}

func (s *mvScreen) numbers() {
	if s.bar == nil {
		return
	}
	done, all := s.st.Copied+s.st.Checked, 2*s.st.Total
	comparing := s.st.Catching && s.st.Step < mvCatchCopy
	if comparing {
		all = s.st.Total
	}
	s.bar.Part = 0
	if all > 0 {
		s.bar.Part = math.Min(1, float64(done)/float64(all))
	}
	s.pct.Text = fmt.Sprintf("%d%%", int(s.bar.Part*100))
	if s.st.Catching && s.st.Total == 0 {
		s.pct.Text, s.amount.Text = "", ""
		return
	}
	what := "Copying: " + vmFormatBytes(s.st.Copied) + " of " + vmFormatBytes(s.st.Total)
	if s.st.Checked > 0 {
		what = "Reading the copy back: " + vmFormatBytes(s.st.Checked) + " of " + vmFormatBytes(s.st.Total)
	}
	if comparing {
		what = "Compared " + vmFormatBytes(s.st.Copied) + " of " + vmFormatBytes(s.st.Total)
	} else if s.st.Catching {
		what = "Changed since the copy: " + spSize(s.st.Changed)
	}
	if s.st.Rate > 0 && all > done {
		what += "  ·  " + spSize(int64(s.st.Rate)) + "/s  ·  about " + mvTimeLeft(float64(all-done)/s.st.Rate) + " left"
	}
	s.amount.Text = what
}

func mvTimeLeft(seconds float64) string {
	switch m := int(math.Ceil(seconds / 60)); {
	case m <= 1:
		return "1 minute"
	case m < 60:
		return fmt.Sprintf("%d minutes", m)
	default:
		return fmt.Sprintf("%d h %02d min", m/60, m%60)
	}
}

func mvText(text string, size float64, weight int, tone ui.Tone) *ui.Label {
	l := ui.Text(text, size, weight, tone)
	l.Wrap = true
	return l
}

func mvCard(kids ...ui.Widget) *ui.Box {
	b := ui.VBox(10, kids...)
	b.StyleFn = func(x *ui.Ctx) ui.Style {
		return ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineToken, BorderW: 1, Radius: 8, Padding: ui.Uniform(14)}
	}
	return b
}

func mvDriveName(d mvDisk) string { return vmNonEmpty(d.Name, fmt.Sprintf("Drive %d", d.Number)) }

func mvDriveLine(d mvDisk) string {
	parts := []string{vmFormatBytes(d.Bytes)}
	if d.Bus != "" {
		parts = append(parts, d.Bus)
	}
	if d.Serial != "" {
		parts = append(parts, "serial "+d.Serial)
	}
	return strings.Join(append(parts, fmt.Sprintf("disk %d in Windows", d.Number)), "  ·  ")
}

// mvHolds says what is on a drive, for the person about to erase it.
func mvHolds(d mvDisk) string {
	if d.Style == "Dynamic" {
		return vmNonEmpty(strings.Join(d.Volumes, ", "), "part of a dynamic volume")
	}
	var out []string
	for _, p := range d.Parts {
		if p.Kind != "data" && p.Kind != "other" {
			continue
		}
		name := p.Label
		if p.Letter != "" {
			name = strings.TrimSpace(p.Letter + ": " + p.Label)
		}
		if name == "" {
			name = vmNonEmpty(p.About, "a partition without a letter")
		}
		switch {
		case p.FS != "" && p.Used > 0:
			name += " (" + vmFormatBytes(p.Used) + " used)"
		case p.FS == "":
			name += " (" + vmFormatBytes(p.Bytes) + ", not readable by Windows)"
		}
		out = append(out, name)
	}
	if len(out) == 0 {
		return "Empty"
	}
	return strings.Join(out, ", ")
}

func (s *mvScreen) render() {
	s.bar, s.scroll.MinH = nil, 0
	s.tabs.Active = s.tab
	s.showStrip()
	closed := s.shell != nil && s.shell.Limited && (mvNeedsAdmin(s.tab) || s.tab == mvTabSpace && s.space.view == spViewClean)
	s.refresh.Hidden = s.tab == mvTabLive || s.page == mvPageCopy && s.tab == mvTabMove || closed && s.tab != mvTabSpace
	s.refresh.Disabled = s.reading || s.leaving || s.space.loading
	s.refresh.Tooltip = ""
	if s.tab != mvTabFiles {
		s.hold(s.refresh)
	}
	s.refresh.Text = "Refresh"
	if s.tab == mvTabSpace && !s.space.sized && s.space.x == nil || s.tab != mvTabSpace && s.tab != mvTabFiles && s.facts == nil {
		s.refresh.Text = "Read drives"
	}
	if s.reading {
		s.refresh.Text = "Reading drives…"
	}
	var kids, foot []ui.Widget
	if closed && s.tab != mvTabSpace {
		kids = s.adminPage()
	} else if s.tab == mvTabParts {
		kids, foot = s.partsPage()
	} else if s.tab == mvTabHealth {
		kids = s.healthPage()
	} else if s.tab == mvTabSpace {
		kids, foot = s.spacePage()
	} else if s.tab == mvTabFiles {
		kids, foot = s.filesPage()
	} else if s.tab == mvTabLive {
		kids, foot = s.activityPage()
	} else {
		if s.page != mvPageMoved {
			s.stepper.Go(s.page)
			for i, step := range s.stepper.Steps {
				step.Off = !s.canGo(i)
				if step.Off && i > s.page {
					step.State = ui.StepTodo
				}
			}
			kids = append(kids, s.stepper)
		}
		var page []ui.Widget
		switch s.page {
		case mvPagePick:
			page, foot = s.pickPage()
		case mvPageReview:
			page, foot = s.reviewPage()
		case mvPageCopy:
			page, foot = s.copyPage()
		case mvPageStart:
			page, foot = s.startPage()
		case mvPageMoved:
			page, foot = s.movedPage()
		}
		kids = append(kids, page...)
	}
	if s.shell != nil && s.shell.Limited && !closed {
		kids = append([]ui.Widget{s.adminStrip()}, kids...)
	}
	s.content.Children = kids
	status := mvText(s.say, 12.5, ui.WeightNormal, s.sayTone)
	status.Grow, status.Shrink = 1, true
	// These pages tell about what is picked there.
	status.Hidden = s.say == "" && (s.tab == mvTabSpace && s.space.view != spViewClean || s.tab == mvTabFiles || s.tab == mvTabLive || s.tab == mvTabParts && s.part.do == ptPick && s.shift.guid == "")
	s.foot.Children = append([]ui.Widget{status}, foot...)
	s.foot.Hidden = len(foot) == 0 && s.say == ""
	s.Relay()
}

// canGo says whether a press on a step of Move Windows leads somewhere now
// (rule 472). The copy itself is only shown while there is one.
func (s *mvScreen) canGo(step int) bool {
	if s.st.Running || s.leaving || s.reading {
		return false
	}
	switch step {
	case mvPagePick:
		return true
	case mvPageReview:
		return s.facts != nil && !s.changed() && s.canMoveTo(s.onto())
	case mvPageStart:
		return s.earlier(s.onto()) != nil
	}
	return false
}

// onto is the drive that the steps are about.
func (s *mvScreen) onto() int {
	if s.page == mvPageStart {
		return s.target.Number
	}
	return s.chosen
}

func (s *mvScreen) canMoveTo(number int) bool {
	d := s.facts.disk(number)
	return d != nil && d.Block == "" && !d.Source
}

// changed says that the drives are no longer as they were read.
func (s *mvScreen) changed() bool { return s.st.Erased || s.st.Done }

func (s *mvScreen) goStep(step int) {
	if !s.canGo(step) {
		return
	}
	switch step {
	case mvPagePick:
		s.toDrives()
	case mvPageReview:
		s.chosen, s.st, s.say = s.onto(), mvStatus{}, ""
		s.review()
		s.render()
	case mvPageStart:
		if d := *s.earlier(s.onto()); d.Half {
			s.finish(d)
		} else {
			s.useCopy(d)
		}
	}
}

// toDrives goes back to the first step. After a copy the drives are read
// again, because that list shows its result.
func (s *mvScreen) toDrives() {
	if s.st.Running || s.leaving {
		return
	}
	again := s.changed()
	s.page, s.st, s.say, s.catchErr = mvPagePick, mvStatus{}, "", ""
	if again && !s.busy() {
		s.read()
		return
	}
	s.render()
}

// back is the button of every page behind the first one.
func (s *mvScreen) back() *ui.Button {
	b := ui.SecondaryButton("Back", "", s.toDrives)
	b.Disabled = s.leaving
	return b
}

// findTarget looks for the drive with the copy after the drives were read
// again: another port or slot gives it another number.
func (s *mvScreen) findTarget() {
	var same, any []mvDisk
	for _, d := range s.facts.Disks {
		if s.earlier(d.Number) == nil {
			continue
		}
		any = append(any, d)
		if d.Serial != "" && d.Serial == s.target.Serial || d.UniqueID != "" && d.UniqueID == s.target.UniqueID {
			same = append(same, d)
		}
	}
	if len(same) == 0 {
		same = any // a USB enclosure can give a drive a name of its own
	}
	if len(same) != 1 {
		s.page, s.st, s.catchErr = mvPagePick, mvStatus{}, ""
		s.tell(mvDriveName(s.target)+" with the copy of Windows is not connected, or can't be told apart. Choose the drive again.", ui.ToneMuted)
		return
	}
	s.target, s.half = same[0], same[0].Half
	s.chosen = s.target.Number
}

// waiting is what every page shows while the drives are not known.
func (s *mvScreen) waiting() ui.Widget {
	if s.readErr != "" {
		return ui.Notice("safetyWarn", "Windows could not list the drives. "+s.readErr, ui.ToneBad)
	}
	if s.reading {
		return mvText("Reading the drives of this computer…", 13, ui.WeightNormal, ui.ToneMuted)
	}
	return s.askFirst("The drives have not been read yet", "Drive Toolkit reads them only when you ask for it. This looks at each drive's partitions, free space and health, and changes nothing.", "Read the drives", s.read)
}

// askFirst stands where something is shown once its button was pressed.
func (s *mvScreen) askFirst(title, text, name string, do func()) ui.Widget {
	return mvCard(mvText(title, 14, ui.WeightBold, ui.ToneText), mvText(text, 13, ui.WeightNormal, ui.ToneMuted),
		ui.HBox(0, ui.PrimaryButton(name, do), ui.Spacer()))
}

func (s *mvScreen) pickPage() (page, foot []ui.Widget) {
	if s.facts == nil || s.readErr != "" {
		return []ui.Widget{s.waiting()}, nil
	}
	if source, part := s.facts.source(); source != nil {
		used := mvText(fmt.Sprintf("%s: uses %s of %s.", part.Letter, vmFormatBytes(part.Used), vmFormatBytes(part.Bytes)), 12.5, ui.WeightNormal, ui.ToneMuted)
		page = append(page, mvText("Windows runs from this drive", 13, ui.WeightSemibold, ui.ToneText),
			mvCard(mvText(mvDriveName(*source), 14, ui.WeightBold, ui.ToneText), mvText(mvDriveLine(*source), 12.5, ui.WeightNormal, ui.ToneMuted), mvLayoutOf(*source, s.facts.Letter), used))
		page = append(page, hpNotice(*source, true)...)
	}
	if s.facts.Block != "" {
		return append(page, ui.Notice("safetyWarn", s.facts.Block, ui.ToneBad)), nil
	}
	if s.moved != nil {
		page = append(page, mvCard(ui.HBox(12, mvText("Windows was moved to this drive.", 13, ui.WeightNormal, ui.ToneText), ui.Spacer(),
			ui.SecondaryButton("Start order and the old drive", "", func() { s.page, s.say = mvPageMoved, ""; s.render() }))))
	}
	page = append(page, mvText("Move it to", 13, ui.WeightSemibold, ui.ToneText))
	disks := []mvDisk{}
	for _, d := range s.facts.Disks {
		if !d.Source {
			disks = append(disks, d)
		}
	}
	sort.SliceStable(disks, func(a, b int) bool { return disks[a].Block == "" && disks[b].Block != "" })
	if len(disks) == 0 {
		page = append(page, ui.Notice("about", "No other drive is connected. Put the new drive in this computer, or in a USB enclosure, then press Refresh.", ui.ToneMuted))
	}
	for _, d := range disks {
		page = append(page, s.driveCard(d))
	}
	review := func() { s.say = ""; s.review(); s.render() }
	if d := s.earlier(s.chosen); d != nil { // never lead with erasing a copy
		again := ui.SecondaryButton("Erase and start over…", "", review)
		again.Disabled = s.reading
		return page, []ui.Widget{again, s.goOn(*d)}
	}
	next := ui.PrimaryButton("Review", review)
	next.Disabled = s.chosen < 0 || s.reading
	return page, []ui.Widget{next}
}

// earlier is the drive with this number when it holds a copy of this Windows
// that can be brought up to date or finished.
func (s *mvScreen) earlier(number int) *mvDisk {
	if s.facts == nil {
		return nil
	}
	if d := s.facts.disk(number); d != nil && d.Block == "" && (d.Half || d.Copy != nil && !d.Copy.Used) {
		return d
	}
	return nil
}

// goOn is the button that keeps the earlier copy on a drive.
func (s *mvScreen) goOn(d mvDisk) *ui.Button {
	if d.Half {
		return s.whenRead(ui.PrimaryButton("Continue the copy…", func() { s.finish(d) }))
	}
	return s.whenRead(ui.PrimaryButton("Catch up…", func() { s.useCopy(d) }))
}

// whenRead keeps b off until everything about the drives is known.
func (s *mvScreen) whenRead(b *ui.Button) *ui.Button {
	if s.reading {
		b.Disabled, b.Tooltip = true, "The drives are still being read"
	}
	return b
}

func (s *mvScreen) driveCard(d mvDisk) ui.Widget {
	name := mvText(mvDriveName(d), 14, ui.WeightBold, ui.ToneText)
	line := mvText(mvDriveLine(d), 12.5, ui.WeightNormal, ui.ToneMuted)
	card := mvCard(name, line, mvLayoutOf(d, s.facts.Letter))
	number := d.Number
	if d.Block != "" {
		name.Tone = ui.ToneMuted
		card.Children = append(card.Children, mvText(d.Block, 12.5, ui.WeightNormal, ui.ToneWarn))
		return card
	}
	card.Children = append(card.Children, mvText("On it now: "+mvHolds(d), 12.5, ui.WeightNormal, ui.ToneText))
	card.Children = append(card.Children, hpNotice(d, false)...)
	if d.Half {
		card.Children = append(card.Children, ui.HBox(10, mvText("A copy of this Windows on it was not finished. What is there can be kept.", 12.5, ui.WeightSemibold, ui.ToneWarn), ui.Spacer(), s.goOn(d)))
	}
	if d.Copy != nil {
		when := uiWhen(d.Copy.At)
		if d.Copy.Used {
			card.Children = append(card.Children, mvText("It holds a copy of this Windows from "+when+" that has already been used, so changes cannot be brought over anymore.", 12.5, ui.WeightNormal, ui.ToneMuted))
		} else {
			card.Children = append(card.Children, ui.HBox(10, mvText("Windows was copied to it on "+when+". Catch up brings over only what changed since.", 12.5, ui.WeightSemibold, ui.ToneGood), ui.Spacer(), s.goOn(d)))
		}
	}
	card.Cursor = ui.CursorHand
	card.OnClick = func() { s.chosen, s.say = number, ""; s.render() }
	card.StyleFn = func(x *ui.Ctx) ui.Style {
		st := ui.Style{Background: x.Theme.Surface, Border: x.Theme.LineStrong, BorderW: 1, Radius: 8, Padding: ui.Uniform(14)}
		if s.chosen == number {
			st.Border, st.BorderW, st.Background = x.Theme.Primary, 2, x.Theme.RowSelected
		}
		return st
	}
	return card
}

func (s *mvScreen) reviewPage() (page, foot []ui.Widget) {
	p := s.plan
	win := p.windows()
	_, old := s.facts.source()
	after := fmt.Sprintf("%s: grows from %s to %s.", p.Letter, vmFormatBytes(old.Bytes), vmFormatBytes(win.Bytes))
	if win.Bytes == p.Least {
		after = fmt.Sprintf("%s: stays at %s.", p.Letter, vmFormatBytes(win.Bytes))
	}
	if p.Unused >= growGiB {
		after += fmt.Sprintf(" %s right behind it stays free. You can make a new partition there, or extend %s: later.", vmFormatBytes(p.Unused), p.Letter)
	}
	page = []ui.Widget{
		mvCard(mvText("Now: "+mvDriveName(p.Source), 13, ui.WeightSemibold, ui.ToneText), mvText(mvDriveLine(p.Source), 12.5, ui.WeightNormal, ui.ToneMuted), mvLayoutOf(p.Source, p.Letter),
			mvText("This drive is only read. It stays as it is, so you can always go back to it.", 12.5, ui.WeightNormal, ui.ToneMuted)),
		s.sizeCard(),
		mvCard(mvText("After: "+mvDriveName(p.Target), 13, ui.WeightSemibold, ui.ToneText), mvText(mvDriveLine(p.Target), 12.5, ui.WeightNormal, ui.ToneMuted), mvPlanBar(p),
			mvText(fmt.Sprintf("%s %s is copied, then read back and compared.", after, vmFormatBytes(p.CopyBytes)), 12.5, ui.WeightNormal, ui.ToneText)),
	}
	if d := s.earlier(p.Target.Number); d != nil {
		what := "This drive already holds a copy of this Windows. You do not have to erase it: Catch up brings over only what changed since."
		if d.Half {
			what = "This drive already holds a copy of this Windows that was not finished. You do not have to erase it: what is there can be kept."
		}
		page = append([]ui.Widget{mvCard(ui.HBox(10, mvText(what, 13, ui.WeightSemibold, ui.ToneText), ui.Spacer(), s.goOn(*d)))}, page...)
	}
	page = append(page, hpNotice(p.Source, true)...)
	page = append(page, hpNotice(p.Target, false)...)
	if old.Used > win.Bytes/100*85 {
		page = append(page, ui.Notice("safetyWarn", fmt.Sprintf("%s: is still nearly full at this size: %s of %s is used.", p.Letter, vmFormatBytes(old.Used), vmFormatBytes(win.Bytes)), ui.ToneWarn))
	}
	for _, l := range p.LeftOut {
		page = append(page, ui.Notice("safetyWarn", fmt.Sprintf("%s (%s) is not copied, because Windows cannot read it as an NTFS partition.", mvPartTitle(l), vmFormatBytes(l.Bytes)), ui.ToneWarn))
	}
	if p.BitLocker {
		page = append(page, ui.Notice("about", "BitLocker protects this Windows drive. The copy is written without it. Turn BitLocker on again after you start from the new drive.", ui.ToneMuted))
	}
	erase := ui.Notice("safetyWarn", fmt.Sprintf("Everything on %s is erased: %s.", mvDriveName(p.Target), mvHolds(p.Target)), ui.ToneBad)
	tick := ui.NewConfirmTick(fmt.Sprintf("Erase %s (%s%s)", mvDriveName(p.Target), vmFormatBytes(p.Target.Bytes), mvIf(p.Target.Serial != "", ", serial "+p.Target.Serial)), nil)
	tick.Checked = s.agreed
	run := ui.PrimaryButton("Erase and copy", s.copyNow)
	run.DangerFill = true
	set := func() { run.Disabled = !s.agreed || s.reading || s.sizeErr != ""; s.hold(run) }
	set()
	tick.OnChange = func(on bool) { s.agreed = on; set(); s.Relay() }
	page = append(page, erase, tick)
	return page, []ui.Widget{s.back(), run}
}

func mvIf(on bool, text string) string {
	if on {
		return text
	}
	return ""
}

func mvPartTitle(p mvPart) string {
	if p.Letter != "" {
		return strings.TrimSpace(p.Letter + ": " + p.Label)
	}
	return vmNonEmpty(p.Label, fmt.Sprintf("Partition %d", p.Number))
}

// freezes explains why the work is slow: a drive that keeps going silent is
// reset by Windows each time (rule 471).
func (s *mvScreen) freezes() string {
	if s.st.Stalls < 2 {
		return ""
	}
	d := s.plan.Target
	if s.st.Catching {
		d = s.target
	}
	text := fmt.Sprintf("%s stopped answering %d times. Each time everything waits until Windows has reset it, so this takes much longer than it should.", mvDriveName(d), s.st.Stalls)
	if d.Bus == "USB" {
		text += " The cause is often the USB connection. If it goes on, cancel, plug the drive straight into the computer instead of a USB hub, with another cable if you have one, and start again."
	}
	text += " If it keeps freezing after that, the drive itself may be failing: look at Drive health, and don't keep the only copy of anything on it."
	return text
}

func (s *mvScreen) copyPage() (page, foot []ui.Widget) {
	title := "Copying Windows to " + mvDriveName(s.plan.Target)
	if s.st.Catching {
		title = "Catching up " + mvDriveName(s.target)
		if s.half {
			title = "Finishing the copy on " + mvDriveName(s.target)
		}
	}
	if !s.st.Running {
		title = "The copy stopped"
	}
	s.bar = &mvBar{}
	s.pct = ui.Text("", 14, ui.WeightBold, ui.ToneText)
	s.amount = mvText("", 12.5, ui.WeightNormal, ui.ToneMuted)
	steps := ui.VBox(8)
	for i, name := range s.st.steps() {
		icon, tone := "", ui.ToneMuted
		switch {
		case i < s.st.Step:
			icon, tone = "check", ui.ToneGood
		case i == s.st.Step && s.st.Running:
			icon, tone = "refresh", ui.ToneAccent
		case i == s.st.Step:
			icon, tone = "safetyWarn", ui.ToneBad
		}
		ink := ui.ToneMuted
		weight := ui.WeightNormal
		if i == s.st.Step {
			ink, weight = ui.ToneText, ui.WeightSemibold
		}
		steps.Children = append(steps.Children, ui.HBox(9, mvIcon(icon, tone), mvText(name, 13, weight, ink)))
	}
	card := mvCard(ui.HBox(12, mvText(title, 14, ui.WeightBold, ui.ToneText), ui.Spacer(), s.pct), s.bar, s.amount, steps)
	page = []ui.Widget{card}
	s.numbers()
	if text := s.freezes(); text != "" {
		page = append(page, ui.Notice("safetyWarn", text, ui.ToneWarn))
	}
	if s.st.Running {
		hint, label := "You can keep using this computer. What you change meanwhile is brought over before the computer starts from the new drive.", "Cancel the copy"
		if s.st.Catching {
			hint, label = "Leave the computer alone until this is done. What you save from now on is only on the old drive.", "Cancel"
			if s.stay {
				hint = "You can keep using this computer. What you change meanwhile is brought over before the computer starts from the new drive."
			}
		}
		page = append(page, mvText(hint, 12.5, ui.WeightNormal, ui.ToneMuted))
		if s.st.Why != "" {
			page = append(page, mvText(s.st.Why, 12.5, ui.WeightNormal, ui.ToneMuted))
		}
		stop := ui.SecondaryButton(label, "", nil)
		stop.OnClick = func() {
			s.halting = true
			s.tell("Stopping…", ui.ToneMuted)
			s.eng.Cancel()
			s.render()
		}
		stop.Disabled = s.halting
		return page, []ui.Widget{stop}
	}
	s.say = ""
	what := "Your Windows drive was not changed."
	kept := !s.st.Catching && s.st.Erased && s.st.Step >= mvStepCopy || s.st.Catching && s.half
	if kept {
		what += " The new drive cannot start yet. Press Continue to finish it: what is already copied is compared and kept."
	} else if s.st.Erased {
		what += " The new drive is erased and not usable yet. Start again to use it."
	} else {
		what += " Neither was the new drive."
	}
	if s.st.Catching && !s.half {
		what = "Your Windows drive was not changed. The new drive cannot start until the catch-up is finished."
	}
	if s.st.Canceled {
		page = append(page, ui.Notice("about", "You stopped it. "+what, ui.ToneMuted))
	} else {
		page = append(page, ui.Notice("safetyWarn", s.st.Error+"\n"+what, ui.ToneBad))
	}
	if s.st.Log != "" {
		page = append(page, mvText("Log: "+s.st.Log, 12, ui.WeightNormal, ui.ToneMuted))
	}
	again := s.toDrives
	if kept {
		d := s.target
		if !s.st.Catching {
			d = s.plan.Target
		}
		return page, []ui.Widget{ui.SecondaryButton("Choose a drive again", "", again), ui.PrimaryButton("Continue", func() { s.finish(d) })}
	}
	if s.st.Catching {
		return page, []ui.Widget{ui.SecondaryButton("Copy everything again", "", again), ui.PrimaryButton("Try the catch-up again", s.catchUp)}
	}
	return page, []ui.Widget{ui.PrimaryButton("Start again", again)}
}

func (s *mvScreen) startPage() (page, foot []ui.Widget) {
	name := mvDriveName(s.target)
	text := "Windows is on " + name + ". Every copied part was read back and matched."
	if s.st.Catching && s.st.Done {
		text = "The copy on " + name + " is up to date. " + spSize(s.st.Changed) + " had changed and was read back after copying."
		if s.st.Quick {
			text += " The rest was not read again."
		}
	} else if s.target.Copy != nil {
		text = "Windows was copied to " + name + " on " + uiWhen(s.target.Copy.At) + "."
	}
	page = []ui.Widget{ui.Notice("check", text, ui.ToneGood)}
	if s.half {
		page = []ui.Widget{ui.Notice("about", "The copy on "+name+" was not finished. It is kept: both drives are compared, only what is missing or changed is copied, and then the new drive is made ready to start. Your Windows drive is only read.", ui.ToneMuted)}
	}
	if s.catchErr != "" {
		page = append(page, ui.Notice("safetyWarn", s.catchErr+"\nThe copy on the new drive is as it was before.", ui.ToneBad))
	}
	for _, n := range s.st.Notes {
		page = append(page, ui.Notice("safetyWarn", n, ui.ToneWarn))
	}
	if s.st.Stray > 0 {
		page = append(page, ui.Notice("safetyWarn", spSize(s.st.Stray)+" on the new drive differed although nothing had changed it. It was copied again and matches now. The drive may be losing data, so don't rely on it alone: look at Drive health, and compare everything again in a day or two.", ui.ToneBad))
	}
	off := s.turnsOff()
	if s.held {
		page = append(page, ui.Notice("safetyWarn", "The computer was not "+mvIf(off, "turned off")+mvIf(!off, "restarted")+", so that you can read the warning above first. To go on, press "+mvIf(off, "Turn off now")+mvIf(!off, "Restart now")+".", ui.ToneWarn))
	} else if c := s.target.Copy; c != nil && !c.Image && s.facts != nil && s.facts.Recovery && len(s.st.Notes) == 0 {
		page = append(page, ui.Notice("about", "The new drive has no Windows recovery tools. Windows starts without them. They only help to repair it, and a Windows USB stick does the same.", ui.ToneMuted))
	}
	page = append(page, mvText("How do you want to use it?", 13, ui.WeightSemibold, ui.ToneText))
	both := &ui.Choice{Title: "Keep both drives in", Desc: "The computer restarts from the new drive once. When it works, press one button there to keep starting from it. The old drive is kept offline, so the new Windows cannot change it."}
	if s.target.Bus == "USB" {
		// Windows does not normally start from a drive on a USB cable.
		both = &ui.Choice{Title: "Put the new drive inside, keep the old one", Desc: "The computer turns off. Take the new drive out of its USB enclosure, put it in a free slot in the computer and turn it on. It starts from the new drive once; if it does not, choose the new drive in the computer's start menu. The old drive stays in and is kept offline, so the new Windows cannot change it."}
	}
	pick := ui.NewChoiceGrid(
		&ui.Choice{Title: "Swap the drives", Desc: "The computer turns off. Take the old drive out and put the new one in its place, then turn the computer on."}, both)
	pick.Cols, pick.Selected = 2, s.keep
	pick.OnPick = func(i int) { s.keep = i; s.render() }
	page = append(page, pick)
	do := mvIf(off, "turn off") + mvIf(!off, "restart")
	if s.half {
		page = append(page, mvCard(mvText("Finish the copy", 13, ui.WeightSemibold, ui.ToneText),
			mvText("It reads both drives completely, which takes about as long as reading the old drive once. When it is done, the computer "+mvIf(off, "turns off")+mvIf(!off, "restarts")+". Save your work and close your programs first, and leave the computer alone until then.", 12.5, ui.WeightNormal, ui.ToneText),
			mvText("To keep working meanwhile, press Finish only. You choose later when to start from the new drive.", 12.5, ui.WeightNormal, ui.ToneMuted)),
			mvText("Keep the old drive as it is until you have used the new one for a while.", 12.5, ui.WeightNormal, ui.ToneMuted))
		only := ui.SecondaryButton("Finish only", "", func() { s.stay = true; s.catchUp() })
		run := ui.PrimaryButton("Finish and "+do, func() { s.stay = false; s.catchUp() })
		only.Disabled, run.Disabled = s.reading, s.reading
		s.hold(only)
		s.hold(run)
		return page, []ui.Widget{s.back(), only, run}
	}
	if s.held { // the changes are on the new drive already
		page = append(page, mvText("Keep the old drive as it is until you have used the new one for a while.", 12.5, ui.WeightNormal, ui.ToneMuted))
		more := ui.SecondaryButton("Catch up only", "", func() { s.stay = true; s.catchUp() })
		now := ui.PrimaryButton(mvIf(off, "Turn off now")+mvIf(!off, "Restart now"), s.switchNow)
		for _, b := range []*ui.Button{more, now} {
			b.Disabled = s.leaving || s.reading
			s.hold(b)
		}
		return page, []ui.Widget{s.back(), more, now}
	}
	then := "the computer " + mvIf(off, "turns off") + mvIf(!off, "restarts")
	how := "Files you saved since the last copy are not on the new drive yet. Catch up reads and copies only what changed, and then " + then + "."
	card := mvCard(mvText("Bring the latest changes over first", 13, ui.WeightSemibold, ui.ToneText))
	if s.knows() {
		card.Children = append(card.Children, mvText(how, 12.5, ui.WeightNormal, ui.ToneMuted),
			ui.NewCheckbox("Compare both drives completely", s.whole, func(on bool) { s.whole = on; s.render() }),
			mvText("This also checks the rest of the copy, so choose it when the new drive may be faulty. It takes about as long as reading the old drive once.", 12.5, ui.WeightNormal, ui.ToneMuted))
	} else {
		card.Children = append(card.Children, mvText("Files you saved since the last copy are not on the new drive yet. Catch up copies only what changed, and then "+then+". An older version of Drive Toolkit made this copy, so this time both drives are read completely, which takes about as long as reading the old drive once. The next Catch up reads only what changed.", 12.5, ui.WeightNormal, ui.ToneMuted))
	}
	card.Children = append(card.Children,
		mvText("Save your work and close your programs before you press it, and leave the computer alone until it is done.", 12.5, ui.WeightNormal, ui.ToneText),
		mvText("To keep working meanwhile, press Catch up only. The computer stays on, and you can catch up again whenever you like.", 12.5, ui.WeightNormal, ui.ToneMuted))
	page = append(page, card, mvText("Keep the old drive as it is until you have used the new one for a while.", 12.5, ui.WeightNormal, ui.ToneMuted))
	skip := ui.SecondaryButton(mvIf(off, "Turn off")+mvIf(!off, "Restart")+" without the changes", "", s.switchNow)
	only := ui.SecondaryButton("Catch up only", "", func() { s.stay = true; s.catchUp() })
	run := ui.PrimaryButton("Catch up and "+do, func() { s.stay = false; s.catchUp() })
	for _, b := range []*ui.Button{skip, only, run} {
		b.Disabled = s.leaving || s.reading
		s.hold(b)
	}
	return page, []ui.Widget{s.back(), skip, only, run}
}

// knows says whether the copy says what it holds, so a Catch up can read only
// what changed. A copy that was just made always does.
func (s *mvScreen) knows() bool {
	return s.target.Copy == nil || s.target.Copy.Changes != "" || s.st.Catching && s.st.Done
}

// turnsOff says whether a drive has to be moved by hand before the new start.
func (s *mvScreen) turnsOff() bool { return s.keep == 0 || s.target.Bus == "USB" }

func (s *mvScreen) switchNow() {
	if s.leaving {
		return
	}
	s.leaving = true
	s.tell(mvIf(s.turnsOff(), "Turning off…")+mvIf(!s.turnsOff(), "Restarting…"), ui.ToneMuted)
	s.render()
	keep, off, disk := s.keep != 0, s.turnsOff(), s.target.Number
	go func() {
		err := s.eng.Switch(disk, keep, off)
		s.Post(func() {
			if err != nil {
				s.leaving = false
				s.tell(err.Error()+". You can also choose the new drive in the computer's own start menu.", ui.ToneBad)
			}
			s.render()
		})
		if err != nil {
			return
		}
		mvRest(2 * time.Minute) // a program can keep Windows from closing
		s.Post(func() {
			s.leaving = false
			s.tell("Windows is still running. A program may have kept it from closing. Close your programs, then try again.", ui.ToneBad)
			s.render()
		})
	}()
}

// catchUp brings the changes over and then does what the page says.
func (s *mvScreen) catchUp() {
	if s.busy() || s.leaving || s.reading {
		return
	}
	s.eng.StopScan()
	if err := s.eng.CatchUp(s.target.Number, s.whole); err != nil {
		s.tell(err.Error(), ui.ToneBad)
		s.render()
		return
	}
	s.page, s.say, s.catchErr, s.held = mvPageCopy, "", "", false
	s.st = mvStatus{Running: true, Catching: true}
	s.follow()
	s.render()
}

// caughtUp ends a catch-up: a finished one goes on with the switch; one that
// stopped before it wrote anything leaves the earlier copy usable.
func (s *mvScreen) caughtUp(st mvStatus) {
	s.say = ""
	switch {
	case st.Done:
		s.page, s.half = mvPageStart, false
		s.whole = false
		if s.held = !s.stay && mvWarns(st); !s.held && !s.stay {
			s.switchNow()
			return
		}
	case !st.Erased && !s.half:
		s.page = mvPageStart
		s.catchErr = st.Error
		if st.Canceled {
			s.catchErr = "You stopped the catch-up."
		}
	}
	s.render()
}

// mvWarns says whether a finished catch-up has to be read about before the
// computer starts from the new drive. Missing recovery tools are no reason:
// Windows starts without them, and waiting changes nothing about it.
func mvWarns(st mvStatus) bool {
	for _, n := range st.Notes {
		if !strings.HasPrefix(n, mvNoRecovery) {
			return true
		}
	}
	return st.Stray > 0
}

// useCopy opens the last page for a drive that was copied earlier.
func (s *mvScreen) useCopy(d mvDisk) {
	s.target, s.st, s.say, s.catchErr = d, mvStatus{}, "", ""
	s.page, s.keep, s.half, s.stay, s.whole, s.held = mvPageStart, 1, false, false, false, false
	s.render()
}

// finish opens the last page for a copy that stopped before it was finished.
func (s *mvScreen) finish(d mvDisk) {
	s.useCopy(d)
	s.half = true
	s.render()
}

func (s *mvScreen) movedPage() (page, foot []ui.Widget) {
	page = []ui.Widget{ui.Notice("check", "This Windows runs from "+s.moved.New+". The move worked.", ui.ToneGood)}
	if s.settling {
		page = append(page, mvText("Turning Windows Recovery on for the new drive…", 13, ui.WeightNormal, ui.ToneMuted))
	}
	for _, n := range s.notes {
		page = append(page, ui.Notice("safetyWarn", n, ui.ToneWarn))
	}
	if s.moved.Was {
		page = append(page, ui.Notice("about", "BitLocker was on for the old drive and is off here. Turn it on again in Windows under Manage BitLocker.", ui.ToneMuted))
	}
	page = append(page, mvText("Make this the drive the computer always starts from. Until then a restart goes back to the old one.", 13, ui.WeightNormal, ui.ToneText))
	if s.facts != nil {
		page = append(page, s.oldDrive())
	} else {
		page = append(page, s.waiting())
	}
	always := ui.PrimaryButton("Always start from this drive", nil)
	always.OnClick = func() {
		always.Disabled = true
		go func() {
			err := s.eng.StartHere()
			s.Post(func() {
				if err != nil {
					s.tell(err.Error(), ui.ToneBad)
				} else {
					s.tell("This computer now starts from "+s.moved.New+".", ui.ToneGood)
				}
				s.render()
			})
		}()
	}
	s.hold(always)
	done := ui.SecondaryButton("Show the drives", "", func() { s.page, s.say = mvPagePick, ""; s.render() })
	return page, []ui.Widget{done, always}
}

// oldDrive shows how the new Windows treats the drive it came from.
func (s *mvScreen) oldDrive() ui.Widget {
	var old *mvDisk
	for i, d := range s.facts.Disks {
		if s.moved.OldID != "" && d.UniqueID == s.moved.OldID {
			old = &s.facts.Disks[i]
		}
	}
	card := mvCard(mvText("Your old drive: "+s.moved.Old, 14, ui.WeightBold, ui.ToneText))
	if old == nil {
		card.Children = append(card.Children, mvText("It is not connected.", 12.5, ui.WeightNormal, ui.ToneMuted))
		return card
	}
	use := func(label, how string) *ui.Button {
		b := ui.SecondaryButton(label, "", func() {
			if s.reading {
				return
			}
			s.reading = true
			s.tell("Working…", ui.ToneMuted)
			s.render()
			go func() {
				err := s.eng.UseOld(how)
				s.Post(func() {
					s.reading = false
					s.read()
					if err != nil {
						s.tell(err.Error(), ui.ToneBad)
						s.render()
					}
				})
			}()
		})
		b.Disabled = s.reading
		s.hold(b)
		return b
	}
	state, buttons := "", []ui.Widget{}
	switch {
	case old.Offline:
		state = "It is offline: this Windows does not open it and cannot change it. You can still start the old Windows from it."
		buttons = []ui.Widget{use("Open it read-only", "read"), use("Use it as a normal drive", "use")}
	case old.ReadOnly:
		state = "It is connected read-only: you can open and copy its files, and nothing can change them."
		buttons = []ui.Widget{use("Take it offline", "offline"), use("Use it as a normal drive", "use")}
	default:
		state = "It is connected as a normal drive, so files on it can be changed."
		buttons = []ui.Widget{use("Take it offline", "offline"), use("Open it read-only", "read")}
	}
	card.Children = append(card.Children, mvText(state, 12.5, ui.WeightNormal, ui.ToneMuted), ui.HBox(8, buttons...))
	return card
}

func mvIcon(name string, tone ui.Tone) ui.Widget {
	return &ui.Fixed{Node: ui.Node{FixedW: 16, FixedH: 16}, PaintFn: func(x *ui.Ctx, c ui.Canvas, r ui.Rect) {
		if name == "" {
			c.StrokeRoundRect(r.Inset(ui.Uniform(4)), 4, 1, x.Theme.LineStrong)
			return
		}
		ui.Icon(c, name, r, tone.Color(x.Theme))
	}}
}

// mvBar is the progress bar.
type mvBar struct {
	ui.Node
	Part float64
}

func (b *mvBar) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: 8} }
func (b *mvBar) Layout(_ *ui.Ctx, r ui.Rect)          { b.Bounds = r }
func (b *mvBar) Event(*ui.Ctx, *ui.Event) bool        { return false }
func (b *mvBar) Paint(x *ui.Ctx, c ui.Canvas) {
	c.FillRoundRect(b.Bounds, 4, x.Theme.Surface3)
	if r := b.Bounds; b.Part > 0 {
		r.W = math.Max(8, r.W*b.Part)
		c.FillRoundRect(r, 4, x.Theme.Primary)
	}
}

// mvBlock is one partition of a drawn drive.
type mvBlock struct {
	title, size string
	kind        string
	bytes, used int64
	part        mvPart // what it stands for; Offset 0 for nothing that can be picked
}

// mvLayout draws a drive's partitions side by side, each wide enough to see.
type mvLayout struct {
	ui.Node
	blocks []mvBlock
	pick   func(mvPart) // set where a click picks one
	sel    int64        // the picked one's offset
	hover  int          // 1 for the first
}

func (l *mvLayout) Measure(_ *ui.Ctx, a ui.Size) ui.Size { return ui.Size{W: a.W, H: 46} }
func (l *mvLayout) Layout(_ *ui.Ctx, r ui.Rect)          { l.Bounds = r }

func (l *mvLayout) at(p ui.Point) int {
	if !l.Bounds.Contains(p) || len(l.blocks) == 0 {
		return -1
	}
	x := l.Bounds.X
	for i, w := range l.widths(l.Bounds.W) {
		if p.X >= x && p.X < x+w && l.blocks[i].part.Offset > 0 {
			return i
		}
		x += w + 3
	}
	return -1
}

func (l *mvLayout) Event(x *ui.Ctx, e *ui.Event) bool {
	switch e.Kind {
	case ui.MouseMove:
		if n := l.at(e.Pos); n+1 != l.hover {
			l.hover, l.Tooltip, l.Cursor = n+1, "", ui.CursorArrow
			if n >= 0 {
				b := l.blocks[n]
				l.Tooltip = b.title + ", " + b.size
				if b.used > 0 {
					l.Tooltip += ", " + vmFormatBytes(b.used) + " used"
				}
				if l.pick != nil {
					l.Cursor = ui.CursorHand
				}
			}
			x.Invalidate()
		}
	case ui.MouseLeave:
		l.hover = 0
		x.Invalidate()
	case ui.MouseDown:
		return l.pick != nil && l.at(e.Pos) >= 0
	case ui.MouseUp:
		if n := l.at(e.Pos); l.pick != nil && n >= 0 {
			l.pick(l.blocks[n].part)
			return true
		}
	}
	return false
}

// widths shares the bar's width: small partitions keep a least width and the
// others share the rest by size.
func (l *mvLayout) widths(total float64) []float64 {
	const gap, least = 3, 56
	room := total - gap*float64(len(l.blocks)-1)
	out := make([]float64, len(l.blocks))
	small := make([]bool, len(l.blocks))
	low := math.Min(least, room/float64(len(l.blocks)))
	for again := true; again; {
		again = false
		sum, left := int64(0), room
		for i, b := range l.blocks {
			if small[i] {
				left -= low
			} else {
				sum += b.bytes
			}
		}
		for i, b := range l.blocks {
			switch {
			case small[i]:
				out[i] = low
			case sum > 0:
				out[i] = left * float64(b.bytes) / float64(sum)
				if out[i] < low {
					small[i], again = true, true
				}
			}
		}
	}
	return out
}

func (l *mvLayout) Paint(x *ui.Ctx, c ui.Canvas) {
	t := x.Theme
	if len(l.blocks) == 0 {
		c.StrokeRoundRect(l.Bounds, 6, 1, t.LineStrong)
		return
	}
	at := l.Bounds.X
	for i, w := range l.widths(l.Bounds.W) {
		b := l.blocks[i]
		r := ui.Rect{X: at, Y: l.Bounds.Y, W: w, H: l.Bounds.H}
		at += w + 3
		fill, edge := t.Surface3, t.LineStrong
		switch b.kind {
		case "windows":
			fill, edge = ui.Mix(t.Primary, 0.16, t.Surface), t.Primary
		case "data":
			fill, edge = ui.Mix(t.Success, 0.14, t.Surface), t.Success
		case "free":
			fill = t.Surface
		}
		if l.pick != nil && i+1 == l.hover {
			fill = ui.Mix(t.Ink, 0.06, fill)
		}
		c.FillRoundRect(r, 6, fill)
		if b.used > 0 && b.bytes > 0 {
			u := r
			u.H = 4
			u.Y = r.Bottom() - 4
			u.W = r.W * math.Min(1, float64(b.used)/float64(b.bytes))
			c.PushClip(r.Inset(ui.Uniform(1)))
			c.FillRect(u, edge)
			c.PopClip()
		}
		c.StrokeRoundRect(r, 6, 1, edge)
		if l.sel > 0 && b.part.Offset == l.sel {
			c.StrokeRoundRect(r, 6, 2.5, t.Ink)
		}
		title, small := t.SansFont(12, ui.WeightSemibold), t.SansFont(11, ui.WeightNormal)
		c.Text(title, t.Ink, r.X+7, r.Y+5, ui.TextFits(c, title, b.title, r.W-12))
		c.Text(small, t.Ink2, r.X+7, r.Y+22, ui.TextFits(c, small, b.size, r.W-12))
	}
}

var mvKindTitles = map[string]string{"start": "Start", "reserved": "Reserved", "recovery": "Recovery", "other": "Other"}

// mvLayoutOf draws a drive as it is; system is the letter Windows runs from.
func mvLayoutOf(d mvDisk, system string) *mvLayout {
	l := &mvLayout{}
	if d.Style == "Dynamic" {
		l.blocks = []mvBlock{{title: vmNonEmpty(strings.Join(d.Volumes, ", "), "In use"), size: "Part of a dynamic volume", kind: "other", bytes: d.Bytes}}
		return l
	}
	if d.empty() {
		l.blocks = []mvBlock{{title: "Empty", size: vmFormatBytes(d.Bytes), kind: "free", bytes: d.Bytes, part: mvPart{Kind: "empty", Offset: growMiB, Bytes: d.Bytes}}}
		return l
	}
	at := int64(0)
	open := ptFree(d)
	gap := func(to int64) {
		for _, f := range open {
			if f.Offset >= at && f.Offset < to {
				l.blocks = append(l.blocks, mvBlock{title: "Free", size: vmFormatBytes(f.Bytes), kind: "free", bytes: f.Bytes, part: f})
			}
		}
	}
	for _, p := range d.Parts {
		gap(p.Offset)
		at = p.Offset + p.Bytes
		if p.Kind == "reserved" {
			continue // 16 MB nobody needs to see
		}
		b := mvBlock{title: mvKindTitles[p.Kind], size: vmFormatBytes(p.Bytes), kind: p.Kind, bytes: p.Bytes, used: p.Used, part: p}
		if p.Kind == "other" && p.About != "" {
			b.title = p.About
		}
		if p.Kind == "data" {
			b.title = mvPartTitle(p)
			if d.Source && p.Letter == system {
				b.kind = "windows"
			}
		}
		l.blocks = append(l.blocks, b)
	}
	gap(d.Bytes)
	return l
}

func mvPlanBar(p mvPlan) ui.Widget {
	l := &mvLayout{}
	for _, n := range p.Parts {
		if n.Kind == "reserved" {
			continue
		}
		b := mvBlock{title: mvKindTitles[n.Kind], size: vmFormatBytes(n.Bytes), kind: n.Kind, bytes: n.Bytes}
		for _, old := range p.Source.Parts {
			if n.From == old.Number && n.From != 0 {
				b.title, b.used = mvPartTitle(old), old.Used
			}
		}
		l.blocks = append(l.blocks, b)
	}
	if p.Unused >= growGiB {
		l.blocks = append(l.blocks, mvBlock{title: "Free", size: vmFormatBytes(p.Unused), kind: "free", bytes: p.Unused})
	}
	return l
}
