//go:build drivetoolkit

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
	"serverinventory/src/app/nativeui/screens"
)

// evEngine finishes at once whatever a button starts, or fails at it, so that
// the pages behind it can be reached too. No drive is behind it.
type evEngine struct {
	mvFakeEngine
	calls  []string
	fail   bool
	runs   bool // work goes on until it is stopped
	update bool // a newer version waits
}

func (e *evEngine) did(what string) error {
	e.with(func() { e.calls = append(e.calls, what) })
	return nil
}
func (e *evEngine) wrong() string {
	if e.fail {
		return "The drive stopped answering"
	}
	return ""
}
func (e *evEngine) Start(p mvPlan) error {
	if e.runs {
		e.did("copy")
		return e.mvFakeEngine.Start(p)
	}
	e.with(func() {
		e.plan, e.st = &p, mvStatus{Done: !e.fail, Erased: true, Step: mvStepCopy, Error: e.wrong()}
	})
	return e.did("copy")
}
func (e *evEngine) CatchUp(disk int, whole bool) error {
	if e.runs {
		e.did("catch up")
		return e.mvFakeEngine.CatchUp(disk, whole)
	}
	e.with(func() {
		e.st = mvStatus{Catching: true, Done: !e.fail, Erased: true, Step: mvCatchBoot, Changed: growGiB, Error: e.wrong()}
	})
	return e.did("catch up")
}
func (e *evEngine) Cancel() { e.did("cancel"); e.mvFakeEngine.Cancel() }
func (e *evEngine) Switch(int, bool, bool) error {
	e.did("switch")
	return errors.New("The computer did not restart")
}
func (e *evEngine) UseOld(how string) error {
	e.did("old drive " + how)
	return e.mvFakeEngine.UseOld(how)
}
func (e *evEngine) StartHere() error { return e.did("start here") }
func (e *evEngine) Shift(disk int, id string, by int64) error {
	if e.runs {
		e.did("shift")
		return e.mvFakeEngine.Shift(disk, id, by)
	}
	e.setShift(mvStatus{Done: !e.fail, Error: e.wrong()}, nil)
	return e.did("shift")
}
func (e *evEngine) ContinueShift() error {
	if e.runs {
		e.did("continue shift")
		return e.mvFakeEngine.ContinueShift()
	}
	e.setShift(mvStatus{Done: !e.fail, Error: e.wrong()}, nil)
	return e.did("continue shift")
}
func (e *evEngine) Part(c ptChange) error {
	e.with(func() { e.part = ptStatus{Do: c.Do, Done: "It is done.", Error: e.wrong()} })
	return e.did(fmt.Sprint("partition ", c.Do))
}
func (e *evEngine) Scan(letter string) error {
	x := spExample()
	e.with(func() {
		e.scan = spScan{Letter: letter, Index: x, Bytes: x.nodes[x.root].Bytes, Files: 700, Used: 454 * growGiB, Took: time.Second, When: time.Now()}
	})
	return e.did("scan " + letter)
}
func (e *evEngine) StopScan() {
	running := false
	e.with(func() { running, e.scan.Running = e.scan.Running, false })
	if running {
		e.did("stop scan")
	}
}
func (e *evEngine) Measure(letter string) error {
	e.with(func() {
		e.clean = spCleanStatus{Letter: letter}
		for i, k := range spKinds {
			e.clean.Items = append(e.clean.Items, spClean{spKind: k, State: spSized, Bytes: int64(i+1) * growGiB})
		}
	})
	return e.did("measure " + letter)
}
func (e *evEngine) Clean(letter string, keys []string) error {
	if e.runs {
		e.did("clean")
		return e.mvFakeEngine.Clean(letter, keys)
	}
	e.with(func() {
		e.clean.Done, e.clean.Freed, e.clean.Error = true, 3*growGiB, e.wrong()
		for i := range e.clean.Items {
			if state := &e.clean.Items[i]; strings.Contains(strings.Join(keys, ","), state.Key) {
				state.State = spCleaned
			}
		}
	})
	return e.did("clean " + strings.Join(keys, ","))
}
func (e *evEngine) FilesLook(ask flAsk) error {
	items := []flItem{{Path: "2019", Dir: true}}
	for i, n := range []string{"Beach.mp4", "Garden.jpg", "Invoice.pdf", "Song.mp3", `2019\Wedding.mp4`, "Copy of Song.mp3"} {
		items = append(items, flFile(n, int64(i*i+1)*137*growMiB, 40*i*i))
	}
	st := flStatus{Looking: true, Done: true, Do: ask.Do, Look: &flLook{Root: ask.Root, Items: items}, Groups: []flGroup{{Bytes: items[4].Bytes, Files: []flItem{items[4], items[6]}}}}
	if ask.Links {
		st.Look = nil
		st.Links = []flFound{
			{At: `C:\Users\Jim\Harbor`, Link: flLink{Kind: flkFolder, To: `E:\Games\Harbor`, Dir: true}},
			{At: `C:\Users\Jim\Old photos`, Link: flLink{Kind: flkFolder, To: `D:\Old\Photos`, Dir: true}, State: flsBroken}}
	}
	e.with(func() { e.ask, e.files = ask, st })
	return e.did(fmt.Sprint("look ", ask.Do))
}
func (e *evEngine) FilesRun(p flPlan) error {
	if e.runs {
		e.did("files")
		return e.mvFakeEngine.FilesRun(p)
	}
	e.with(func() {
		do := p.Do
		e.ran, e.lastPath, e.last = &p, "77", flLine{Do: &do, Root: p.Root, At: "2026-12-24T05:00:00Z"}
		e.files = flStatus{Done: true, Do: p.Do, Of: len(p.Steps), Steps: len(p.Steps), Journal: "77"}
		if e.fail {
			e.files.Failed, e.files.Steps = []flSkip{{"Beach.mp4", "Another program uses it"}}, len(p.Steps)-1
		}
	})
	return e.did(fmt.Sprint("files ", p.Do))
}
func (e *evEngine) FilesUndo(journal string) error {
	e.with(func() {
		e.undone, e.lastPath, e.files = journal, "", flStatus{Undoing: true, Done: true, Of: 3, Steps: 3}
	})
	return e.did("undo")
}
func (e *evEngine) LinkSpot(string, string) flSpot { e.did("look at the place"); return flSpot{} }
func (e *evEngine) SaveTable(name string, write func(io.Writer) error) (string, error) {
	e.did("save " + name)
	return e.mvFakeEngine.SaveTable(name, write)
}
func (e *evEngine) PauseShift()            { e.did("pause"); e.mvFakeEngine.PauseShift() }
func (e *evEngine) StopClean()             { e.did("stop cleaning"); e.mvFakeEngine.StopClean() }
func (e *evEngine) FilesStop()             { e.did("stop files"); e.mvFakeEngine.FilesStop() }
func (e *evEngine) Show(path string) error { return e.did("show " + path) }
func (e *evEngine) WatchStart() error {
	e.with(func() { e.watch = acExample() })
	return e.did("watch")
}
func (e *evEngine) WatchStop() { e.did("watch stop"); e.mvFakeEngine.WatchStop() }
func (e *evEngine) PickFolder(string, string) (string, error) {
	e.did("pick a folder")
	return `D:\Media`, nil
}
func (e *evEngine) PickFile(string, string) (string, error) {
	e.did("pick a file")
	return `D:\Media\Beach.mp4`, nil
}

// evUpdates stands for the updater and the window that extends a drive;
// nothing is downloaded, installed or changed.
type evUpdates struct{ e *evEngine }

func (a evUpdates) Get(context.Context, string, any) error { return nil }
func (a evUpdates) Post(_ context.Context, path string, body, out any) error {
	raw, _ := json.Marshal(body)
	a.e.did(path + string(raw))
	answer := map[string]any{}
	if ask, _ := body.(map[string]any); path == "/api/drive-expansion" {
		letter, _ := ask["letter"].(string)
		facts := screens.GrowFacts{Computer: "PC", Letters: []string{"C", "D"}, Letter: vmNonEmpty(letter, "C"), Style: "GPT", DiskBytes: 900 * growGiB, Layout: "one", Part: 1, Bytes: 400 * growGiB, SizeMax: 800 * growGiB, VolumeBytes: 400 * growGiB, FreeBytes: 20 * growGiB,
			Parts: []screens.GrowPart{{Number: 1, Offset: growMiB, Bytes: 400 * growGiB, Kind: "basic", Letter: vmNonEmpty(letter, "C")}}}
		answer = map[string]any{"facts": facts, "available": 800 * growGiB, "id": "1",
			"plan":     screens.GrowPlan{Facts: facts, Bytes: 800 * growGiB, DiskBytes: 900 * growGiB},
			"activity": screens.GrowActivity{ID: "1", Target: "_local", Success: !a.e.fail, Error: a.e.wrong(), Steps: []string{"Extended"}, After: &facts}}
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

type evWindow struct {
	*mvUITest
	e      *evEngine
	outer  []string // what the window around the pages was asked for
	broken string
}

// evOpen is a window as it is after the app started, or after the drives were
// read.
func evOpen(t *testing.T, open func() *evEngine, read, limited bool) *evWindow {
	t.Helper()
	e := open()
	w := &evWindow{e: e}
	w.mvUITest = mvOpenWith(t, e, func(h *mvShell) {
		h.Limited, h.Upd = limited, screens.NewUpdater(evUpdates{e})
		h.OpenLogs = func() error { w.outer = append(w.outer, "logs"); return nil }
		h.Elevate = func(...string) error { w.outer = append(w.outer, "elevate"); return errors.New("You said no") }
		h.Quit = func() { w.outer = append(w.outer, "quit") }
	})
	w.s.grow = evUpdates{e}
	if e.update {
		w.s.shell.Upd.Set(&screens.UpdateState{Status: "available", Available: true, CanDownload: true, CanCheck: true, AutoCheck: true, InstalledVersion: "0.4.0", LatestVersion: "0.4.1", Notes: []string{"A test."}}, false, false)
	}
	w.settle()
	if read {
		w.s.read()
		w.settle()
	}
	return w
}

// settle waits until nothing more comes from the work behind the window.
func (w *evWindow) settle() {
	quiet, limit := time.NewTimer(8*time.Millisecond), time.After(5*time.Second)
	if w.e.runs {
		limit = time.After(100 * time.Millisecond) // it does not come to rest
	}
	for {
		select {
		case f := <-w.q:
			f()
			quiet.Reset(8 * time.Millisecond)
			continue
		case <-quiet.C:
			if !w.s.reading && !w.s.started && !w.s.busy() && !w.s.files.watched && !w.s.part.watched && !w.s.space.watched {
				w.u.Layout()
				return
			}
			quiet.Reset(8 * time.Millisecond)
		case <-limit:
			w.u.Layout()
			return
		}
	}
}

// evLayer is what a click can reach: the top dialog, or the window.
func (w *evWindow) layer() ui.Widget {
	if o := w.u.Overlays(); len(o) > 0 {
		return o[len(o)-1].Widget
	}
	return w.s
}

type evControl struct {
	name string
	do   func()
}

var (
	evOdd    = regexp.MustCompile(`%!|<nil>|NaN|0x[0-9a-f]{6}|runtime error`)
	evNumber = regexp.MustCompile(`[0-9]+`)
)

// chosen says that this picks what the page has picked already: a drive's
// card, or a favorite that is the folder shown.
func (c evControl) chosen(page string) bool {
	name := strings.TrimSuffix(c.name, " (2)")
	if strings.Contains(name, "of a drawing") {
		return true // there may be nothing at that spot
	}
	if name == "card" {
		return strings.Contains(page, "Catch up brings over") || strings.Contains(page, "was not finished")
	}
	switch {
	case strings.HasPrefix(name, "icon Do this "), strings.HasPrefix(name, "select ") && strings.Contains(page, "Rename"):
		return true // two changes that are the same yet, or the set that is there
	case name == "select Close all", strings.HasPrefix(name, "select ") && strings.HasSuffix(name, " levels"):
		return true // nothing deeper is open
	case name == "button Refresh" && strings.Contains(page, "No folder chosen yet"):
		return true
	}
	option := strings.TrimPrefix(name, "select ")
	return option != name && strings.Contains(page, strings.Trim(option, `"`))
}

// controls lists everything a person can press or change now. The same name
// finds the same control in a window that was opened again.
func (w *evWindow) controls() []evControl {
	var out []evControl
	count := map[string]int{}
	add := func(name string, do func()) {
		count[name]++
		if n := count[name]; n > 1 {
			name = fmt.Sprintf("%s (%d)", name, n)
		}
		out = append(out, evControl{name, do})
	}
	mvWalk(w.layer(), func(x ui.Widget) {
		at := x.Base()
		if at.Disabled {
			return
		}
		click := func() {
			r := at.Bounds
			p := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
			if size := w.u.WindowSize(); r.W <= 0 || p.X < 0 || p.Y < 0 || p.X > size.W || p.Y > size.H || !w.over(x, p) {
				w.reveal(x)
				r = at.Bounds
				p = ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
			}
			if !w.over(x, p) {
				w.broken = "it cannot be reached with the mouse"
				return
			}
			w.click(p, ui.ButtonLeft)
		}
		switch v := x.(type) {
		case *ui.Button:
			add("button "+v.Text, click)
		case *ui.LinkButton:
			add("link "+v.Text, click)
		case *ui.IconButton:
			add("icon "+v.Label, click)
		case *ui.Slider:
			add("slider", click)
		case *ui.Checkbox:
			add("tick "+v.Text, click)
		case *ui.ConfirmTick:
			add("tick "+v.Text, click)
		case *ui.SegSwitch:
			for i := range v.Items {
				if i := i; i != v.Active && !v.Off[i] {
					add("switch "+v.Items[i], func() { v.Pick(i) })
				}
			}
		case *ui.Stepper:
			for i, step := range v.Steps {
				if i := i; v.OnPick != nil && !step.Off && (step.State == ui.StepDone || step.State == ui.StepOpen) {
					add("step "+step.Name, func() { v.OnPick(i) })
				}
			}
		case *ui.ChoiceGrid:
			for i, c := range v.Choices {
				if i := i; i != v.Selected && !c.Disabled {
					add("choice "+c.Title, func() { v.Selected = i; v.OnPick(i) })
				}
			}
		case *ui.Select:
			for _, o := range v.Options {
				if o := o; o.Value != v.Value && v.OnChange != nil {
					add("select "+o.Text, func() { v.Value = o.Value; v.OnChange(o.Value) })
				}
			}
		case *ui.List:
			middle := ui.Point{X: at.Bounds.X + at.Bounds.W/2, Y: at.Bounds.Y + at.Bounds.H/2}
			for i, key := range v.Order() {
				key := key
				if i > 1 {
					break
				}
				if key != v.Selected && v.OnSelect != nil {
					add(fmt.Sprint("row ", i), func() { v.Selected = key; v.OnSelect(key) })
				}
				if v.OnOpen != nil {
					add(fmt.Sprint("open row ", i), func() { v.OnOpen(key) })
				}
				if v.OnContext != nil {
					add(fmt.Sprint("menu of row ", i), func() { v.OnContext(key, middle) })
				}
				if v.Checks {
					add(fmt.Sprint("tick row ", i), func() {
						v.Checked[key] = !v.Checked[key]
						if v.OnChecked != nil {
							v.OnChecked()
						}
					})
				}
			}
			for i, r := range v.ColumnRects() {
				if col := v.Columns[i]; !col.NoSort && r.W > 0 {
					p := ui.Point{X: r.X + 12, Y: r.Y + v.HeadH()/2}
					add("heading "+col.Title, func() { w.click(p, ui.ButtonLeft) })
				}
			}
		case *ui.Menu:
			for i, item := range v.Items {
				if i := i; item.Action != nil && !item.Disabled {
					add("menu "+item.Text, func() {
						v.Active = i
						w.u.Dispatch(&ui.Event{Kind: ui.KeyDown, Key: ui.KeyEnter})
					})
				}
			}
		case *acCards, *mvLayout, *spDeep, *spTree, *spRings, *spBars:
			for i, part := range []float64{.03, .2, .5, .8} {
				part := part
				press := func(button int) {
					w.reveal(x)
					w.click(ui.Point{X: at.Bounds.X + at.Bounds.W*part, Y: at.Bounds.Y + at.Bounds.H/2}, button)
				}
				add(fmt.Sprintf("spot %d of a drawing", i), func() { press(ui.ButtonLeft) })
				if i == 2 {
					add("menu of a drawing", func() { press(ui.ButtonRight) })
				}
			}
		case *ui.TextField:
			if v.OnChange != nil && v.Value != "7" {
				add("type "+v.Label, func() { v.Value = "7"; v.OnChange("7") })
			}
		case *ui.Box:
			if v.OnClick != nil {
				add("card", click)
			}
		}
	})
	return out
}

func (w *evWindow) click(p ui.Point, button int) {
	w.u.Dispatch(&ui.Event{Kind: ui.MouseMove, Pos: p})
	w.u.Dispatch(&ui.Event{Kind: ui.MouseDown, Button: button, Pos: p, Clicks: 1})
	w.u.Dispatch(&ui.Event{Kind: ui.MouseUp, Button: button, Pos: p, Clicks: 1})
}

// over says whether a click at p goes to x or to something inside it.
func (w *evWindow) over(x ui.Widget, p ui.Point) bool {
	hit := ui.HitTest(w.layer(), p)
	if hit == nil {
		return false
	}
	found := false
	mvWalk(x, func(in ui.Widget) { found = found || in == hit })
	return found
}

// reveal scrolls to x, as a person does.
func (w *evWindow) reveal(x ui.Widget) {
	mvWalk(w.layer(), func(o ui.Widget) {
		s, ok := o.(*ui.Scroll)
		if !ok {
			return
		}
		inside := false
		mvWalk(s, func(in ui.Widget) { inside = inside || in == x })
		if inside {
			top := x.Base().Bounds.Y - s.Bounds.Y + s.Offset
			s.ScrollTo(&w.u.Ctx, top, top+x.Base().Bounds.H)
			w.u.Layout()
		}
	})
}

// looks sums up all a person sees, and all that was asked of the drives.
func (w *evWindow) looks() string {
	w.u.Layout()
	svg := nativeuitest.SVG(w.u, w.u.WindowSize())
	if w.e == nil {
		return svg
	}
	return svg + strings.Join(w.e.calls, "|") + strings.Join(w.outer, "|") + w.h.Clip + fmt.Sprint(w.e.reads, w.e.saved)
}

func (w *evWindow) page() string {
	var o []string
	mvWalk(w.layer(), func(x ui.Widget) {
		switch v := x.(type) {
		case *ui.Label:
			o = append(o, v.Text)
		case *ui.TextField:
			o = append(o, v.Value)
		}
	})
	return strings.Join(o, " / ")
}

// stuck says that no control leads back from this page (rule 472): James had
// to close the app to leave the page after a catch-up he stopped.
func (w *evWindow) stuck() bool {
	s := w.s
	if s.busy() || s.leaving || s.reading || s.settling || len(w.u.Overlays()) > 0 {
		return false
	}
	switch s.tab {
	case mvTabMove:
		if s.page == mvPagePick || s.shell.Limited {
			return false
		}
	case mvTabParts:
		if s.part.do == ptPick && s.shift.guid == "" || s.shell.Limited || s.shift.left != nil {
			return false
		}
	default:
		return false // these pages have one level
	}
	for _, c := range w.controls() {
		switch c.name {
		case "button Back", "button Choose a drive again", "button Start again", "button Show the drives", "step Choose the new drive":
			return false
		}
	}
	return true
}

// press does one thing and says what is wrong with it, if anything.
func (w *evWindow) press(name string) (problem string) {
	defer func() {
		if p := recover(); p != nil {
			problem = fmt.Sprintf("panic: %v\n%s", p, debug.Stack())
		}
	}()
	for _, c := range w.controls() {
		if c.name != name {
			continue
		}
		before := w.looks()
		w.broken = ""
		c.do()
		w.settle()
		if w.broken != "" {
			return w.broken
		}
		if w.looks() == before {
			return "nothing happens"
		}
		return ""
	}
	return "it is gone"
}

// TestMoveEveryButton presses every button and changes every setting on every
// page it can get to, one window per way there (rule 469). Each must do
// something a person can see, and none may break the window. The short run
// goes a little into each page; DRIVE_TOOLKIT_FULL=1 goes on for longer.
func TestMoveEveryButton(t *testing.T) {
	t.Cleanup(func() { mvRest = time.Sleep })
	budget := 2 * time.Second
	if os.Getenv("DRIVE_TOOLKIT_FULL") != "" {
		budget = 5 * time.Minute
	}
	engine := func(f func() mvFacts, change func(*evEngine)) func() *evEngine {
		return func() *evEngine {
			e := &evEngine{mvFakeEngine: mvFakeEngine{facts: f(), limits: ptLimits{Least: 60 * growGiB, Most: 900 * growGiB}}}
			if change != nil {
				change(e)
			}
			return e
		}
	}
	for name, c := range map[string]struct {
		make          func() *evEngine
		read, limited bool
	}{
		"first opened":        {engine(ptTestFacts, nil), false, false},
		"not administrator":   {engine(ptTestFacts, nil), false, true},
		"an update":           {engine(ptTestFacts, func(e *evEngine) { e.update = true }), false, false},
		"drives read":         {engine(ptTestFacts, nil), true, false},
		"healthy and worn":    {engine(hpExampleFacts, nil), true, false},
		"work fails":          {engine(ptTestFacts, func(e *evEngine) { e.fail = true }), true, false},
		"work goes on":        {engine(ptTestFacts, func(e *evEngine) { e.runs = true }), true, false},
		"an earlier copy":     {engine(mvCopiedFacts, nil), true, false},
		"an unfinished copy":  {engine(mvHalfFacts, func(e *evEngine) { mvHalfDisk(&e.facts).Half = true }), true, false},
		"a stopped partition": {engine(ptTestFacts, func(e *evEngine) { e.left = &shJob{Title: "D: Files", DiskName: "Example"} }), true, false},
		"runs from the copy": {engine(func() mvFacts {
			f := mvTestFacts()
			f.OldID = "old-id"
			f.Disks = append(f.Disks, mvDisk{Number: 4, Name: "Old", UniqueID: "old-id", Bus: "NVMe", Bytes: 4000 * growGiB, Sector: 512, Style: "GPT", Health: "Healthy", Offline: true})
			return f
		}, func(e *evEngine) { e.moved = &mvMoved{Old: "Old", OldID: "old-id", New: "New", Was: true} }), true, false},
	} {
		c := c
		t.Run(name, func(t *testing.T) {
			goesOn := c.make().runs
			mvRest = func(d time.Duration) {
				if d /= 200; goesOn || d > time.Millisecond {
					d = 40 * time.Millisecond // the window goes on asking
				}
				time.Sleep(d)
			}
			type way struct {
				steps []string
				kind  string // the words of the page it leads to
			}
			hash := func(w *evWindow) string {
				h := sha256.Sum256([]byte(w.looks()))
				return string(h[:])
			}
			todo, seen, pressed, visits := []way{{}}, map[string]bool{}, map[string]bool{}, map[string]int{}
			problems := map[string]string{}
			tries := 0
			for end := time.Now().Add(budget); len(todo) > 0 && time.Now().Before(end); {
				// The page looked at the least comes first.
				next := 0
				for i, w := range todo {
					if visits[w.kind] < visits[todo[next].kind] {
						next = i
					}
				}
				at := todo[next].steps
				visits[todo[next].kind]++
				todo = append(todo[:next], todo[next+1:]...)
				again := func() *evWindow {
					w := evOpen(t, c.make, c.read, c.limited)
					for _, step := range at {
						if p := w.press(step); p != "" && p != "nothing happens" {
							return nil
						}
					}
					return w
				}
				w := again()
				if w == nil {
					continue
				}
				h := hash(w)
				if seen[h] {
					continue
				}
				seen[h] = true
				where := w.page()
				if len(where) > 80 {
					where = where[:80]
				}
				for _, x := range w.controls() {
					key := where + " > " + x.name
					if pressed[key] {
						continue
					}
					pressed[key] = true
					now := again()
					if now == nil {
						t.Errorf("%v cannot be repeated", at)
						break
					}
					tries++
					shown := now.page()
					p := now.press(x.name)
					for try := 0; try < 3 && p == "it is gone"; try++ { // a list that was drawn a moment later
						if now = again(); now == nil {
							break
						}
						shown, p = now.page(), now.press(x.name)
					}
					if now == nil {
						continue
					}
					if p != "" {
						if p == "nothing happens" && x.chosen(shown) {
							continue
						}
						problems[key] = p + "  after " + strings.Join(at, ", ")
						continue
					}
					words := now.page()
					if odd := evOdd.FindString(words); odd != "" {
						problems[key] = fmt.Sprintf("the page says %q  after %s", odd, strings.Join(at, ", "))
					}
					if now.stuck() {
						problems[key] = "no way back from this page  after " + strings.Join(at, ", ")
					}
					if len(at) < 9 {
						todo = append(todo, way{append(append([]string{}, at...), x.name), evNumber.ReplaceAllString(words, "")})
					}
				}
			}
			keys := []string{}
			for k := range problems {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				t.Errorf("%s\n    %s", k, problems[k])
			}
			t.Logf("%d controls on %d pages pressed, %d ways left", tries, len(seen), len(todo))
		})
	}
}
