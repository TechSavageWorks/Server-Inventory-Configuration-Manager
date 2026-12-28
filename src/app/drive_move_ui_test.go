//go:build drivetoolkit

package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
	"serverinventory/src/app/nativeui/screens"
)

type mvFakeEngine struct {
	mu     sync.Mutex
	facts  mvFacts
	st     mvStatus
	plan   *mvPlan
	keep   *bool
	off    bool
	change *ptChange
	part   ptStatus
	limits ptLimits
	limErr error
	moved  *mvMoved
	here   bool
	old    string
	refuse error

	shift   mvStatus
	shiftBy int64
	left    *shJob
	resumed bool

	reads    int // how often drives were asked for anything
	again    bool
	slow     chan bool // when set, the drives show first and the rest waits for it
	measured int
	scans    int
	scan     spScan
	clean    spCleanStatus
	cleaned  []string
	from     int
	caught   []int
	shown    string
	saved    string

	files    flStatus
	ask      flAsk
	ran      *flPlan
	undone   string
	last     flLine
	lastPath string
	picks    []string
	spot     flSpot

	watch   acView
	watched int
	whole   bool // the last catch-up compares everything
	asked   acAsk
}

func (e *mvFakeEngine) WatchStart() error {
	e.with(func() { e.watched++; e.watch.Running = true })
	return nil
}
func (e *mvFakeEngine) WatchStop() { e.with(func() { e.watch.Running = false }) }
func (e *mvFakeEngine) Watch(ask acAsk) acView {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.asked = ask
	return e.watch
}

func (e *mvFakeEngine) FilesLook(ask flAsk) error {
	e.ask, e.files = ask, flStatus{Running: true, Looking: true, Do: ask.Do}
	return nil
}
func (e *mvFakeEngine) FilesRun(p flPlan) error {
	e.ran, e.files = &p, flStatus{Running: true, Do: p.Do, Of: len(p.Steps), OfBytes: 2 * p.Bytes}
	return nil
}
func (e *mvFakeEngine) FilesUndo(journal string) error {
	e.undone, e.files = journal, flStatus{Running: true, Undoing: true}
	return nil
}
func (e *mvFakeEngine) FilesStatus() flStatus { return e.files }
func (e *mvFakeEngine) FilesStop()            { e.files.Running, e.files.Canceled = false, true }
func (e *mvFakeEngine) FilesLast() (string, flLine, int) {
	return e.lastPath, e.last, len(e.lastPath)
}
func (e *mvFakeEngine) FilesGuard() flGuard { return flTestGuard() }
func (e *mvFakeEngine) FilesThere(root, dest string) flThere {
	return flThere{Together: root[0] == dest[0]}
}
func (e *mvFakeEngine) LinkSpot(at, to string) flSpot { return e.spot }
func (e *mvFakeEngine) PathThere(string) bool         { return true }
func (e *mvFakeEngine) PickFile(title, at string) (string, error) {
	return e.PickFolder(title, at)
}
func (e *mvFakeEngine) PickFolder(string, string) (string, error) {
	if len(e.picks) == 0 {
		return "", nil
	}
	p := e.picks[0]
	e.picks = e.picks[1:]
	return p, nil
}

func (e *mvFakeEngine) Letters() ([]spVolume, error) {
	return []spVolume{{Letter: "C"}, {Letter: "E"}}, nil
}
func (e *mvFakeEngine) Volumes() ([]spVolume, error) {
	e.with(func() { e.reads++ })
	return []spVolume{{"C", "Windows", 476 * growGiB, 22 * growGiB}, {"E", "Games", 1863 * growGiB, 640 * growGiB}}, nil
}
func (e *mvFakeEngine) Scan(letter string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.scans++
	e.scan = spScan{Running: true, Letter: letter, Used: 454 * growGiB, Bytes: 120 * growGiB, Files: 412034}
	return nil
}
func (e *mvFakeEngine) ScanStatus() spScan {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.scan
	switch st.Letter {
	case "C":
		st.Volume = spVolume{"C", "Windows", 476 * growGiB, 22 * growGiB}
	case "E":
		st.Volume = spVolume{"E", "Games", 1863 * growGiB, 640 * growGiB}
	}
	return st
}
func (e *mvFakeEngine) StopScan()              { e.with(func() { e.scan.Running = false }) }
func (e *mvFakeEngine) Show(path string) error { e.shown = path; return nil }
func (e *mvFakeEngine) SaveTable(name string, write func(io.Writer) error) (string, error) {
	var b strings.Builder
	err := write(&b)
	e.saved = b.String()
	return `C:\Users\Alex\Documents\` + name, err
}
func (e *mvFakeEngine) with(do func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	do()
}
func (e *mvFakeEngine) Measure(letter string) error {
	e.with(func() {
		e.measured++
		e.clean = spCleanStatus{Running: true, Letter: letter}
		for _, k := range spKinds {
			e.clean.Items = append(e.clean.Items, spClean{spKind: k})
		}
	})
	return nil
}
func (e *mvFakeEngine) Clean(_ string, keys []string) error {
	e.with(func() { e.cleaned, e.clean.Running, e.clean.Cleaning = keys, true, true })
	return nil
}
func (e *mvFakeEngine) StopClean() {
	e.with(func() { e.clean.Running, e.clean.Cleaning = false, false })
}
func (e *mvFakeEngine) CleanStatus() spCleanStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.clean
	st.Items = append([]spClean(nil), st.Items...)
	return st
}

func (e *mvFakeEngine) Shift(_ int, _ string, by int64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.shiftBy, e.shift = by, mvStatus{Running: true}
	return nil
}
func (e *mvFakeEngine) ContinueShift() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.resumed, e.shift = true, mvStatus{Running: true}
	return nil
}
func (e *mvFakeEngine) PauseShift() {
	e.setShift(mvStatus{Canceled: true, Erased: true, Error: "context canceled"}, &shJob{Title: "D: Files", DiskName: "Example NVMe 500 GB"})
}
func (e *mvFakeEngine) setShift(st mvStatus, left *shJob) {
	e.mu.Lock()
	e.shift, e.left = st, left
	e.mu.Unlock()
}
func (e *mvFakeEngine) Part(c ptChange) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.change, e.part = &c, ptStatus{Running: true, Do: c.Do}
	return nil
}

func (e *mvFakeEngine) PartStatus() ptStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.part
}

func (e *mvFakeEngine) Limits(ptChange) (ptLimits, error) { return e.limits, e.limErr }

func (e *mvFakeEngine) ShiftStatus() mvStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.shift
}
func (e *mvFakeEngine) Shifting() (*shJob, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.left, nil
}

func (e *mvFakeEngine) Look(again bool, show func(mvFacts)) (mvFacts, error) {
	var slow chan bool
	e.with(func() { e.reads++; e.again, slow = again, e.slow })
	if slow != nil {
		early := lkCopy(e.facts)
		for i := range early.Disks {
			early.Disks[i].Check, early.Disks[i].Copy, early.Disks[i].Half = nil, nil, false
		}
		show(mvCheckDisks(early))
		<-slow
	}
	return mvCheckDisks(lkCopy(e.facts)), nil
}
func (e *mvFakeEngine) Start(p mvPlan) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.plan, e.st = &p, mvStatus{Running: true}
	return nil
}
func (e *mvFakeEngine) Status() mvStatus {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.st
}
func (e *mvFakeEngine) set(st mvStatus) {
	e.mu.Lock()
	e.st = st
	e.mu.Unlock()
}
func (e *mvFakeEngine) Cancel() {
	e.set(mvStatus{Canceled: true, Error: "context canceled", Erased: true, Step: mvStepCopy})
}
func (e *mvFakeEngine) Switch(disk int, keep, off bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.keep, e.off, e.from = &keep, off, disk
	return e.refuse
}
func (e *mvFakeEngine) CatchUp(disk int, whole bool) error {
	e.with(func() {
		e.whole, e.caught, e.st = whole, append(e.caught, disk), mvStatus{Running: true, Catching: true}
	})
	return nil
}
func (e *mvFakeEngine) Moved() *mvMoved           { return e.moved }
func (e *mvFakeEngine) Settle() ([]string, error) { return nil, nil }
func (e *mvFakeEngine) StartHere() error          { e.here = true; return nil }
func (e *mvFakeEngine) UseOld(how string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.old = how
	for i := range e.facts.Disks {
		if d := &e.facts.Disks[i]; d.UniqueID == e.moved.OldID {
			d.Offline, d.ReadOnly = how == "offline", how == "read"
		}
	}
	return nil
}

type mvUITest struct {
	t *testing.T
	s *mvScreen
	u *ui.UI
	q chan func()
	h *nativeuitest.Host
}

// mvUI opens the window and presses the button that reads the drives.
func mvUI(t *testing.T, e *mvFakeEngine) *mvUITest {
	t.Helper()
	m := mvOpen(t, e)
	m.s.read()
	return m
}

func mvOpen(t *testing.T, e *mvFakeEngine) *mvUITest {
	t.Helper()
	return mvOpenWith(t, e, func(*mvShell) {})
}

func mvOpenWith(t *testing.T, e mvEngine, change func(*mvShell)) *mvUITest {
	t.Helper()
	nativeuitest.LoadIcons(t)
	ui.Motion.Setting = "off"
	s := newMoveScreen(e, nil)
	h := nativeuitest.NewHost()
	u := ui.NewUI(ui.Light, h, s)
	u.Resize(ui.Size{W: 980, H: 720})
	m := &mvUITest{t: t, s: s, u: u, q: make(chan func(), 64), h: h}
	s.Post = func(f func()) { m.q <- f }
	s.Relay, s.Ctx = u.Layout, func() *ui.Ctx { return &u.Ctx }
	shell := &mvShell{Prefs: mvLoadPrefs(t.TempDir()), Upd: screens.NewUpdater(nil),
		WindowsDark: func() bool { return os.Getenv("NATIVE_PREVIEW_DARK") != "" },
		Show: func(dark bool) {
			u.SetTheme(ui.Light)
			if dark {
				u.SetTheme(ui.Dark)
			}
		}, OpenLogs: func() error { return nil }, Quit: func() {}}
	change(shell)
	s.attach(shell)
	s.showTheme()
	s.Start()
	return m
}

func (m *mvUITest) until(what string, ok func() bool) {
	m.t.Helper()
	limit := time.After(10 * time.Second)
	for !ok() {
		select {
		case f := <-m.q:
			f()
		case <-limit:
			m.t.Fatalf("%s never happened; the window shows:\n%s", what, m.text())
		}
	}
}

func mvWalk(w ui.Widget, f func(ui.Widget)) {
	if !ui.Visible(w) {
		return
	}
	f(w)
	for _, c := range w.Base().Children {
		mvWalk(c, f)
	}
	if s, ok := w.(*ui.Scroll); ok && len(s.Children) == 0 {
		mvWalk(s.Content, f)
	}
}

func (m *mvUITest) text() string {
	var out []string
	mvWalk(m.s, func(w ui.Widget) {
		switch v := w.(type) {
		case *ui.Label:
			out = append(out, v.Text)
		case *ui.Button:
			out = append(out, "["+v.Text+"]")
		case *ui.Checkbox:
			out = append(out, v.Text)
		}
	})
	return strings.Join(out, "\n")
}

func (m *mvUITest) button(name string) *ui.Button {
	m.t.Helper()
	var found *ui.Button
	mvWalk(m.s, func(w ui.Widget) {
		if b, ok := w.(*ui.Button); ok && b.Text == name {
			found = b
		}
	})
	if found == nil {
		m.t.Fatalf("no button %q in:\n%s", name, m.text())
	}
	return found
}

func (m *mvUITest) press(name string) {
	m.t.Helper()
	b := m.button(name)
	if b.Disabled {
		m.t.Fatalf("%q is off", name)
	}
	b.OnClick()
}

func (m *mvUITest) shows(words ...string) {
	m.t.Helper()
	for _, w := range words {
		if !strings.Contains(m.text(), w) {
			m.t.Fatalf("missing %q in:\n%s", w, m.text())
		}
	}
}

func (m *mvUITest) shot(name string) {
	nativeuitest.Render(m.t, m.u, ui.Size{W: 980, H: 720}, name)
}

func TestMoveWindow(t *testing.T) {
	f := mvTestFacts()
	e := &mvFakeEngine{facts: f}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.shot("1-choose")
	if !m.button("Review").Disabled {
		t.Fatal("Review is on with no drive chosen")
	}
	var target mvDisk
	for _, d := range m.s.facts.Disks {
		if d.Block == "" {
			target = d
		}
	}
	mvWalk(m.s, func(w ui.Widget) {
		if b, ok := w.(*ui.Box); ok && b.OnClick != nil {
			b.OnClick()
		}
	})
	if m.s.chosen != target.Number {
		t.Fatalf("chose %d, not %d", m.s.chosen, target.Number)
	}
	m.shot("1-chosen")
	m.press("Review")
	m.shows("Everything on " + target.Name + " is erased")
	if !m.button("Erase and copy").Disabled {
		t.Fatal("the drive can be erased without the tick")
	}
	m.s.copyNow()
	if e.plan != nil {
		t.Fatal("erased without the tick")
	}
	size := func(i int) {
		var grid *ui.ChoiceGrid
		mvWalk(m.s, func(w ui.Widget) {
			if g, ok := w.(*ui.ChoiceGrid); ok {
				grid = g
			}
		})
		grid.OnPick(i)
	}
	size(mvSizeSame)
	m.shows("C: stays at 400 GB", "stays free")
	m.shot("2-review-same")
	size(mvSizeTyped)
	m.shows("C: grows from 400 GB to 802 GB")
	m.s.agreed = true
	m.s.typed.Value = "12"
	m.s.typed.OnChange("12")
	m.shows("Type a whole number from 401 to")
	if m.s.copyNow(); e.plan != nil || !m.button("Erase and copy").Disabled {
		t.Fatal("a size that does not fit was accepted")
	}
	m.s.typed.Value = "600"
	m.s.typed.OnChange("600")
	m.shows("C: grows from 400 GB to 600 GB")
	m.shot("2-review-typed")
	m.s.agreed = false
	m.s.render()
	mvWalk(m.s, func(w ui.Widget) {
		if tick, ok := w.(*ui.ConfirmTick); ok {
			if target.Serial == "" || !strings.Contains(tick.Text, target.Serial) || !strings.Contains(tick.Text, target.Name) {
				t.Fatalf("the tick does not name the drive: %s", tick.Text)
			}
			tick.Checked = true
			tick.OnChange(true)
		}
	})
	m.shot("2-review")
	m.press("Erase and copy")
	if e.plan == nil || e.plan.Target.Number != target.Number {
		t.Fatal("the copy did not start on the chosen drive")
	}
	if e.plan.Want != 600*growGiB || e.plan.windows().Bytes != 600*growGiB {
		t.Fatalf("not the typed size: %+v", e.plan.windows())
	}
	e.set(mvStatus{Running: true, Erased: true, Step: mvStepCopy, Total: 200 * growGiB, Copied: 120 * growGiB, Rate: 900e6})
	m.until("the progress", func() bool { return m.s.bar != nil && m.s.bar.Part > 0 })
	m.shows("30%", "Cancel the copy")
	m.shot("3-copy")
	m.press("Cancel the copy")
	m.until("the stop", func() bool { return !m.s.st.Running })
	m.shows("You stopped it", "Your Windows drive was not changed", "what is already copied is compared and kept")
	m.button("Continue")
	m.press("Choose a drive again")
	m.until("the drive list", func() bool { return !m.s.reading })
	m.press("Review")
	m.s.agreed = true
	m.s.copyNow()
	e.set(mvStatus{Done: true, Erased: true, Step: mvStepBoot})
	m.until("the end", func() bool { return m.s.page == mvPageStart })
	m.shot("4-start")
	// A drive on a USB cable has to go inside the computer first.
	m.shows("Catch up and turn off")
	m.press("Turn off without the changes")
	m.until("the order", func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.keep != nil })
	if !*e.keep || !e.off {
		t.Fatalf("keep %t, off %t", *e.keep, e.off)
	}
	e.keep, m.s.leaving = nil, false
	m.s.plan.Target.Bus = "NVMe"
	m.s.st.Running = true
	m.s.progress(mvStatus{Done: true, Erased: true, Step: mvStepBoot})
	m.shot("4-start-both")
	e.refuse = errors.New("The firmware said no")
	m.press("Restart without the changes")
	m.until("the refusal", func() bool { return !m.s.leaving })
	if e.keep == nil || !*e.keep || e.off {
		t.Fatal("not a restart from the new drive")
	}
	m.shows("The firmware said no")
}

func TestMoveWindowBlockedAndExtend(t *testing.T) {
	f := mvTestFacts()
	f.UEFI = false
	m := mvUI(t, &mvFakeEngine{facts: f})
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.shows("older BIOS mode")
	m.s.tabs.Pick(mvTabParts)
	m.shows("Click a partition or free room")
}

func TestMoveWindowFirstStart(t *testing.T) {
	f := mvTestFacts()
	f.OldID = "old-id"
	f.Disks = append(f.Disks, mvDisk{Number: 4, Name: "Samsung SSD 980 500GB", UniqueID: "old-id", Bus: "NVMe", Bytes: 4000 * growGiB, Sector: 512, Style: "GPT", Health: "Healthy", Offline: true})
	e := &mvFakeEngine{facts: f, moved: &mvMoved{Old: "Samsung SSD 980 500GB", OldID: "old-id", New: "WD_BLACK SN850X 2TB", Was: true}}
	m := mvUI(t, e)
	m.until("the first start", func() bool { return !m.s.settling && m.s.facts != nil })
	m.shows("runs from WD_BLACK SN850X 2TB", "BitLocker was on")
	m.shot("6-first-start")
	m.shows("It is offline", "Your old drive: Samsung SSD 980 500GB")
	m.press("Open it read-only")
	m.until("the old drive read-only", func() bool { return !m.s.reading && strings.Contains(m.text(), "connected read-only") })
	m.press("Take it offline")
	m.until("the old drive offline", func() bool { return !m.s.reading && strings.Contains(m.text(), "It is offline") })
	if e.old != "offline" {
		t.Fatal(e.old)
	}
	for _, d := range m.s.facts.Disks {
		if d.UniqueID == "old-id" && d.Block == "" {
			t.Fatal("the old drive can be chosen to be erased")
		}
	}
	m.press("Always start from this drive")
	m.until("the new order", func() bool { return e.here && m.s.say != "" })
	m.shows("now starts from")
}

func TestMoveLayoutKeepsSmallPartitionsVisible(t *testing.T) {
	l := &mvLayout{blocks: []mvBlock{{bytes: 300 * growMiB}, {bytes: 900 * growGiB}, {bytes: growGiB}, {bytes: 900 * growGiB}}}
	sum := 0.0
	for _, w := range l.widths(809) {
		if w < 56 {
			t.Fatalf("%.1f px wide", w)
		}
		sum += w
	}
	if sum < 799 || sum > 801 {
		t.Fatalf("%.1f px of 800 used", sum)
	}
}

// mvTestFacts is mvExample with a used new drive and a stick that is too small.
func mvTestFacts() mvFacts {
	f := mvExample()
	f.Disks[1].Style = "GPT"
	f.Disks[1].Parts = []mvPart{{Number: 1, Offset: growMiB, Bytes: 900 * growGiB, Kind: "data", Letter: "E", Label: "Backup", FS: "NTFS", Used: 120 * growGiB, Volume: "v9"}}
	f.Disks = append(f.Disks, mvDisk{Number: 3, Name: "Example USB Stick", Serial: "EX-0003", Bus: "USB", Bytes: 32 * growGiB, Sector: 512, Style: "MBR", Health: "Healthy",
		Parts: []mvPart{{Number: 1, Offset: growMiB, Bytes: 31 * growGiB, Kind: "data", Letter: "F", Label: "STICK", FS: "FAT32", Used: 2 * growGiB}}})
	return f
}

func TestMoveWindowMovesAPartition(t *testing.T) {
	f := mvTestFacts()
	d := &f.Disks[0]
	d.Parts[4].GUID, d.Parts[4].Offset = "files", 410*growGiB
	d.Parts[5].Offset = 455 * growGiB
	e := &mvFakeEngine{facts: f}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.s.tabs.Pick(mvTabParts)
	m.pick(0, d.Parts[4].Offset)
	m.shows("D: Files", "10 GB used")
	m.shot("7-partitions")
	m.press("Move…")
	m.shows("Where should D: go?", "8.3 moves it as far")
	if !m.button("Move D:").Disabled {
		t.Fatal("moved without the tick")
	}
	m.s.shift.amount.Value = "2.5"
	m.s.shift.amount.OnChange("2.5")
	if m.s.shift.by != -2560*growMiB {
		t.Fatal(m.s.shift.by)
	}
	m.shot("7-partition-review")
	m.s.shift.amount.Value = "9"
	m.s.shift.amount.OnChange("9")
	m.shows("Type a number from 0.1 to 8.3")
	m.s.shift.amount.Value = "8.3"
	m.s.shift.amount.OnChange("8.3")
	m.s.shift.agreed = true
	m.s.render()
	m.press("Move D:")
	if want := -(9*growGiB - 700*growMiB); e.shiftBy != want {
		t.Fatalf("%d, not %d", e.shiftBy, want)
	}
	e.setShift(mvStatus{Running: true, Erased: true, Step: shStepMove, Total: 10 * growGiB, Copied: 4 * growGiB, Rate: 300e6}, nil)
	m.until("the progress", func() bool { return m.s.shift.bar != nil && m.s.shift.bar.Part > 0 })
	m.shows("40%", "Pause")
	m.shot("7-partition-moving")
	m.press("Pause")
	m.until("the pause", func() bool { return m.s.shift.left != nil })
	m.shows("not completely moved yet", "Its data is safe")
	m.shot("7-partition-paused")
	m.until("the drives", func() bool { return !m.s.reading })
	m.press("Continue the move")
	if !e.resumed {
		t.Fatal("not continued")
	}
	e.setShift(mvStatus{Done: true}, nil)
	m.until("the end", func() bool { return m.s.shift.done != "" })
	m.shows("The partition is in its new place")

	// A move that a power cut stopped is the first thing the window shows.
	m = mvUI(t, &mvFakeEngine{facts: f, left: &shJob{Title: "D: Files", DiskName: "Example"}})
	m.shows("Continue the move")
}

func TestMoveWindowContinuesAnUnfinishedCopy(t *testing.T) {
	f := mvHalfFacts()
	target := mvHalfDisk(&f)
	target.Half = true
	number := target.Number
	e := &mvFakeEngine{facts: f}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.shows("was not finished. What is there can be kept")
	m.shot("9-unfinished")
	m.press("Continue the copy…")
	m.shows("The copy on", "was not finished", "[Finish only]")
	m.shot("9-continue")
	m.press("Finish only")
	if !m.s.st.Catching || !m.s.stay || m.s.target.Number != number {
		t.Fatalf("not continued: %+v", m.s.st)
	}
	m.s.st.Running = true
	m.s.progress(mvStatus{Catching: true, Step: mvCatchBoot, Erased: true, Error: "The new drive stopped answering"})
	m.shows("The new drive stopped answering", "Press Continue to finish it", "[Continue]")
	if strings.Contains(m.text(), "erased and not usable") {
		t.Fatal("it tells to begin again")
	}
	m.shot("9-stopped")
	// Even when it stops before it wrote anything, it is still unfinished.
	m.s.progress(mvStatus{Catching: true, Step: mvCatchCheck, Error: "no"})
	m.shows("[Continue]")
	m.press("Continue")
	m.s.stay = true
	m.s.progress(mvStatus{Catching: true, Done: true, Erased: true, Step: mvCatchBoot, Changed: 5 * growMiB})
	m.shows("is up to date", "Catch up and")
	if m.s.leaving || e.keep != nil {
		t.Fatal("Finish only started from the new drive")
	}
}

// scan opens the Space page and presses the button that scans a drive.
func (m *mvUITest) scan(letter string) {
	m.t.Helper()
	m.s.tabs.Pick(mvTabSpace)
	m.until("the drives", func() bool { return m.s.space.letter != "" })
	m.s.pickVolume(letter)
	m.s.render()
	m.press("Scan " + letter + ":")
}

// No drive is read until a button is pressed (rule 461).
func TestMoveWindowReadsNothingByItself(t *testing.T) {
	e := &mvFakeEngine{facts: hpExampleFacts()}
	m := mvOpen(t, e)
	quiet := func(when string) {
		t.Helper()
		for until := time.Now().Add(500 * time.Millisecond); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
			for len(m.q) > 0 {
				(<-m.q)()
			}
		}
		if e.reads != 0 || e.scans != 0 || e.measured != 0 || e.watched != 0 || m.s.facts != nil {
			t.Fatalf("%s, %d times read, %d times scanned, %d times measured", when, e.reads, e.scans, e.measured)
		}
	}
	quiet("at the start")
	m.shows("The drives have not been read yet", "[Read the drives]", "[Read drives]")
	m.shot("0-start")
	for _, tab := range []int{mvTabParts, mvTabHealth, mvTabSpace, mvTabFiles, mvTabLive, mvTabSpace} {
		m.s.tabs.Pick(tab)
		quiet("on page " + m.s.tabs.Items[tab])
	}
	m.shows("See what uses the space on C:", "[Scan C:]")
	m.shot("0-start-space")
	m.s.pickVolume("E")
	m.s.space.view = spViewClean
	m.s.render()
	quiet("on another drive")
	m.shows("[Check E:]")
	m.s.space.view = spViewMap
	m.press("Read drives") // names and free space, no scan
	m.until("the names", func() bool { return m.s.space.sized })
	if e.scans != 0 || m.s.space.volumes[1].Label != "Games" {
		t.Fatal(e.scans, m.s.space.volumes)
	}
	m.shows("[Refresh]", "[Scan E:]")
	m.s.tabs.Pick(mvTabMove)
	m.press("Read the drives")
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.shows("Windows runs from this drive")
}

// James, 2026-12-26: "i cannot leave this screen and go back".
func TestMoveWindowGoesBack(t *testing.T) {
	e := &evEngine{mvFakeEngine: mvFakeEngine{facts: mvCopiedFacts()}}
	w := &evWindow{e: e, mvUITest: mvOpenWith(t, e, func(*mvShell) {})}
	w.s.read()
	w.settle()
	s := w.s
	var copied mvDisk
	for _, d := range e.facts.Disks {
		if d.Copy != nil {
			copied = d
		}
	}
	s.useCopy(copied)
	s.caughtUp(mvStatus{Catching: true, Canceled: true, Error: "context canceled"})
	w.u.Layout()
	if s.page != mvPageStart || w.stuck() || s.refresh.Hidden || s.refresh.Disabled {
		t.Fatal(s.page, w.stuck(), s.refresh.Hidden, s.refresh.Disabled)
	}
	// Another port gives the drive another number.
	for i := range e.facts.Disks {
		if e.facts.Disks[i].Number == copied.Number {
			e.facts.Disks[i].Number = 9
		}
	}
	s.refresh.OnClick()
	w.settle()
	if s.page != mvPageStart || s.target.Number != 9 {
		t.Fatal(s.page, s.target.Number)
	}
	// The first pill, with the mouse; then the last one again.
	b := s.stepper.Bounds
	w.click(ui.Point{X: b.X + 20, Y: b.Y + 15}, ui.ButtonLeft)
	w.settle()
	if s.page != mvPagePick || s.catchErr != "" {
		t.Fatal(s.page, s.catchErr)
	}
	if p := w.press("step Start from it"); p != "" || s.page != mvPageStart {
		t.Fatal(p, s.page)
	}
	if p := w.press("button Back"); p != "" || s.page != mvPagePick {
		t.Fatal(p, s.page)
	}
	if p := w.press("step Start from it"); p != "" {
		t.Fatal(p)
	}
	keep := e.facts.Disks
	e.facts.Disks = nil
	for _, d := range keep {
		if d.Number != 9 {
			e.facts.Disks = append(e.facts.Disks, d)
		}
	}
	s.refresh.OnClick()
	w.settle()
	if s.page != mvPagePick || !strings.Contains(s.say, "is not connected") {
		t.Fatal(s.page, s.say)
	}
}

// James, 2026-12-26: "i should also be able to navigate the app while this is
// going".
func TestMoveWindowStaysOpenDuringACopy(t *testing.T) {
	e := &evEngine{mvFakeEngine: mvFakeEngine{facts: mvCopiedFacts()}}
	w := &evWindow{e: e, mvUITest: mvOpenWith(t, e, func(*mvShell) {})}
	s := w.s
	s.read()
	w.settle()
	for _, d := range e.facts.Disks {
		if d.Copy != nil {
			s.useCopy(d)
		}
	}
	s.page = mvPageCopy
	at := mvStatus{Running: true, Catching: true, Step: mvCatchCompare, Total: 460 * growGiB, Copied: 115 * growGiB, Rate: 200 << 20}
	s.progress(at)
	if !s.strip.Hidden {
		t.Error("the strip repeats what the page shows")
	}
	reads := e.reads
	for tab, name := range s.tabs.Items {
		if tab == mvTabMove {
			continue
		}
		s.progress(at)
		if p := w.press("switch " + name); p != "" {
			t.Fatal(name, p)
		}
		if page := w.page(); !strings.Contains(page, "Catching up") || !strings.Contains(page, "25%") {
			t.Errorf("%s does not show the work: %s", name, page)
		}
		if tab != mvTabFiles && tab != mvTabLive && !s.refresh.Disabled {
			t.Error(name, "reads the drives during the copy")
		}
		at.Copied += growGiB
		strip := s.strip.Children[0]
		s.progress(at)
		if s.strip.Children[0] != strip {
			t.Error("the strip is made anew under the mouse")
		}
		at.Copied -= growGiB
	}
	if e.reads != reads {
		t.Error("the drives were read during the copy")
	}
	w.press("switch Partitions")
	w.u.Layout()
	d := s.facts.Disks[0]
	for _, p := range d.Parts {
		if p.Kind == "data" {
			s.part.disk, s.part.at = d.Number, p.Offset
		}
	}
	s.render()
	w.u.Layout()
	held := 0
	mvWalk(s.foot, func(x ui.Widget) {
		if b, ok := x.(*ui.Button); ok {
			if held++; !b.Disabled || b.Tooltip == "" {
				t.Errorf("%s can be pressed during the copy (%q)", b.Text, b.Tooltip)
			}
		}
	})
	if held == 0 {
		t.Error("no partition tools")
	}
	m := w.mvUITest
	m.shot("work-strip")
	if p := w.press("button Show"); p != "" || s.tab != mvTabMove || s.page != mvPageCopy {
		t.Fatal(p, s.tab, s.page)
	}
	w.press("switch Drive health")
	s.stay = true
	s.progress(mvStatus{Catching: true, Done: true, Erased: true, Step: mvCatchBoot, Changed: growGiB})
	if page := w.page(); s.tab != mvTabHealth || !strings.Contains(page, "Catch up / Finished.") {
		t.Fatal(s.tab, page)
	}
	if p := w.press("button Show"); p != "" || s.page != mvPageStart || !s.strip.Hidden {
		t.Fatal(p, s.page)
	}
}
