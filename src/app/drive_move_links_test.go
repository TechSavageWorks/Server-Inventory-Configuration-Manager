//go:build drivetoolkit

package main

import (
	"context"
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

func TestMoveLinksKnowTheirPlace(t *testing.T) {
	g := flTestGuard()
	g.Shell = []string{`E:\My pictures`}
	for place, free := range map[string]bool{
		`C:\`: false, `D:\`: false, `C:\Windows`: false, `C:\Windows\Installer`: false, `C:\Program Files`: false, `C:\Program Files\Game`: true, `C:\Program Files\Game\Data`: true,
		`C:\Program Files\Common Files`: false, `C:\Program Files\Windows Defender`: false, `C:\Program Files\WindowsApps`: false, `C:\ProgramData\Studio`: true, `C:\ProgramData\Package Cache`: false,
		`C:\ProgramData\Microsoft\Windows`: false, `C:\Users`: false, `C:\Users\Jim`: false, `C:\Users\Jim\Documents`: false, `C:\Users\Jim\Documents\Old`: true, `C:\Users\Jim\Projects`: true,
		`C:\Users\Jim\AppData`: false, `C:\Users\Jim\AppData\Local`: false, `C:\Users\Jim\AppData\Local\Studio`: true, `C:\Users\Jim\AppData\Local\Packages`: false, `C:\Users\Jim\AppData\Local\Packages\x`: false,
		`D:\Data`: true, `D:\System Volume Information`: false, `E:\My pictures`: false, `E:\My pictures\2024`: true, `D:\Code\node_modules`: true,
	} {
		if why := g.linked(place); free != (why == "") {
			t.Errorf("%s: %q", place, why)
		}
	}
	l := flLook{Root: `C:\Program Files\Game`, Items: []flItem{flFile("a.dll", 7, 1), {Path: "x", Dir: true, Why: flWhyLink}}}
	p, err := flPlanTrip(l, g, `D:\Games\Game`, flThere{}, nil)
	if err != nil || p.Trip != flLeave || len(p.Steps) != 1 || p.Bytes != 7 || p.Dest != `D:\Games` {
		t.Fatalf("%v %+v", err, p)
	}
	if _, err := flPlanTrip(flLook{Root: `D:\Games\Game`}, g, l.Root, flThere{Exists: true}, &flLink{Kind: flkFolder, To: `D:\Games\Game`}); err != nil {
		t.Fatal(err)
	}
	l.Items = append(l.Items, flItem{Path: "y", Why: "It is kept online only"})
	if _, err := flPlanTrip(l, g, `D:\Games\Game`, flThere{}, nil); err == nil || !strings.Contains(err.Error(), "y cannot be moved") {
		t.Fatal(err)
	}
	l.Items = nil
	for name, p := range map[string]struct {
		to    string
		there flThere
	}{"taken": {`D:\G`, flThere{Exists: true}}, "in itself": {l.Root + `\in`, flThere{}}, "no links": {`D:\G`, flThere{NoLinks: true}}, "no rights": {`D:\G`, flThere{NoRights: true}}, "Windows": {`C:\Windows\G`, flThere{}}} {
		if _, err := flPlanTrip(l, g, p.to, p.there, nil); err == nil {
			t.Error(name)
		}
	}
}

func TestMoveLinksChoosesTheKind(t *testing.T) {
	for _, c := range []struct {
		to   string
		s    flSpot
		want int
	}{{`D:\a`, flSpot{Dir: true}, flkFolder}, {`\\nas\media`, flSpot{Dir: true}, flkSymbolic}, {`D:\a.txt`, flSpot{}, flkSymbolic}, {`D:\a.txt`, flSpot{Limited: true}, flkSymbolic}, {`D:\a`, flSpot{Dir: true, NoLinks: true}, flkShortcut}} {
		if got := flKindFor(c.to, c.s); got != c.want {
			t.Errorf("%s %+v: %s", c.to, c.s, flkNames[got])
		}
	}
	if flKindFits(flkHard, `D:\a.txt`, flSpot{}) == "" || flKindFits(flkHard, `D:\a.txt`, flSpot{Together: true}) != "" || flKindFits(flkFolder, `D:\a.txt`, flSpot{}) == "" {
		t.Error("wrong kinds")
	}
	g := flTestGuard()
	p, err := flPlanLink(g, `C:\Users\Jim\Desktop`, "Films", `D:\Films`, flkShortcut, flSpot{Dir: true})
	if err != nil || p.Steps[0].From != `C:\Users\Jim\Desktop\Films.lnk` {
		t.Fatalf("%v %+v", err, p)
	}
	for name, bad := range map[string]func() error{
		"round in circles": func() error {
			_, err := flPlanLink(g, `D:\Films\in`, "loop", `D:\Films`, flkFolder, flSpot{Dir: true})
			return err
		},
		"taken": func() error {
			_, err := flPlanLink(g, `D:\`, "x", `E:\x`, flkFolder, flSpot{Dir: true, Taken: true})
			return err
		},
		"in Windows": func() error {
			_, err := flPlanLink(g, `C:\Windows`, "x", `E:\x`, flkFolder, flSpot{Dir: true})
			return err
		},
		"a bad name": func() error { _, err := flPlanLink(g, `D:\`, "x?", `E:\x`, flkFolder, flSpot{Dir: true}); return err },
		"limited": func() error {
			_, err := flPlanLink(g, `D:\`, "x", `E:\x`, flkSymbolic, flSpot{Limited: true})
			return err
		},
	} {
		if bad() == nil {
			t.Error(name)
		}
	}
	for _, c := range [][3]string{{`C:\a\b`, `..\c`, `C:\c`}, {`C:\a\b`, `c\d`, `C:\a\c\d`}, {`C:\a\b`, `\x`, `C:\x`}, {`C:\a\b`, `D:\x`, `D:\x`}, {`C:\a`, `..\..`, `C:\`}} {
		if got := flResolve(c[0], c[1]); got != c[2] {
			t.Errorf("%v: %s", c, got)
		}
	}
	there := func(p string) bool { return p == `D:\` || p == `D:\x` }
	for to, want := range map[string]int{`D:\x`: flsWorks, `D:\y`: flsBroken, `F:\x`: flsAway, `\\nas\x`: flsNetwork} {
		if got := flStateOf(to, there); got != want {
			t.Errorf("%s: %s", to, flsNames[got])
		}
	}
}

func TestMoveLinksPointElsewhere(t *testing.T) {
	found := []flFound{
		{At: `C:\G\a`, Link: flLink{Kind: flkFolder, To: `D:\Games\a`, Dir: true}}, {At: `C:\G\b.lnk`, Link: flLink{Kind: flkShortcut, To: `d:\games`, Dir: true}},
		{At: `C:\G\c`, Link: flLink{Kind: flkFolder, To: `D:\Gamesx`, Dir: true}}, {At: `C:\G\d`, Link: flLink{Kind: flkFolder, To: `D:\Games\gone`, Dir: true}},
		{At: `C:\G\e`, Link: flLink{Kind: flkFolder, To: `D:\Games\a`, Dir: true}, Why: "It belongs to Windows"},
	}
	there := func(p string) bool { return p == `E:\New` || p == `E:\New\a` }
	p, err := flPlanAim(`C:\G`, found, `D:\Games\`, `E:\New`, there)
	if err != nil || len(p.Steps) != 2 || p.Steps[0].To != `E:\New\a` || p.Steps[1].To != `E:\New` || p.Steps[1].Now.Kind != flkShortcut || len(p.Skips) != 1 {
		t.Fatalf("%v %+v", err, p)
	}
	if p := flPlanUnlink(`C:\G`, found); len(p.Steps) != 4 || p.Steps[0].Was == nil || p.Steps[0].Now != nil {
		t.Fatalf("%+v", p)
	}
	// Made, turned and removed, and all of that undone.
	f, folder := flStart(`C:\G\a=@D:\Games\a`, `D:\Games\a\1=1`, `E:\New\a\1=1`), t.TempDir()
	before := f.copy()
	aim, _ := flPlanAim(`C:\G`, found[:1], `D:\Games`, `E:\New`, f.Exists)
	flDo(t, f, folder, aim, nil)
	if f.all[`C:\G\a`] != `@E:\New\a` {
		t.Fatal(f.all)
	}
	drop := flPlanUnlink(`C:\G`, []flFound{{At: `C:\G\a`, Link: flLink{Kind: flkFolder, To: `E:\New\a`, Dir: true}}})
	flDo(t, f, folder, drop, nil)
	if f.key(`C:\G\a`) != "" || f.all[`E:\New\a\1`] != "1" {
		t.Fatal(f.all)
	}
	for n := 0; n < 2; n++ {
		journal, _, _ := flLast(folder)
		if st := flTakeBack(t, f, journal); !st.Done || len(st.Failed) > 0 {
			t.Fatalf("%+v", st)
		}
	}
	if !reflect.DeepEqual(before, f.all) {
		t.Fatal(f.all)
	}
}

// flBuildShortcut writes a .lnk the way the format's description says.
func flBuildShortcut(local, unicode, share, rest string, dir bool, flags uint32) []byte {
	raw := make([]byte, 76)
	binary.LittleEndian.PutUint32(raw, 76)
	binary.LittleEndian.PutUint32(raw[4:], 0x00021401)
	binary.LittleEndian.PutUint32(raw[20:], flags)
	if dir {
		binary.LittleEndian.PutUint32(raw[24:], 0x10)
	}
	raw = append(raw, 3, 0, 9, 9, 9) // a list of items
	info := make([]byte, 0x24)
	put := func(at int, text []byte) {
		binary.LittleEndian.PutUint32(info[at:], uint32(len(info)))
		info = append(info, text...)
	}
	binary.LittleEndian.PutUint32(info[4:], 0x1c)
	if local != "" {
		info[8] = 1
		put(16, append([]byte(local), 0))
	}
	if unicode != "" {
		binary.LittleEndian.PutUint32(info[4:], 0x24)
		put(28, append(ntfsEncodeUTF16(unicode), 0, 0))
	}
	if share != "" {
		info[8] = 2
		block := make([]byte, 20)
		binary.LittleEndian.PutUint32(block[8:], 20)
		put(20, append(append(block, share...), 0))
	}
	put(24, append([]byte(rest), 0))
	binary.LittleEndian.PutUint32(info, uint32(len(info)))
	return append(raw, info...)
}

func TestMoveLinksReadsShortcuts(t *testing.T) {
	text := func(b []byte) string { return string(b) }
	for name, c := range map[string]struct {
		raw  []byte
		want string
	}{
		"local":     {flBuildShortcut(`D:\Films`, "", "", "", true, 3), `D:\Films`},
		"unicode":   {flBuildShortcut(`D:\?`, `D:\日本`, "", "", true, 3), `D:\日本`},
		"share":     {flBuildShortcut("", "", `\\nas\media`, `Films`, true, 3), `\\nas\media\Films`},
		"installer": {flBuildShortcut(`D:\Films`, "", "", "", true, 3|1<<12), ``},
		"settings":  {flBuildShortcut(`D:\Films`, "", "", "", true, 1), ``},
	} {
		got, dir := flReadShortcut(c.raw, text)
		if got != c.want || (got != "") != dir {
			t.Errorf("%s: %q", name, got)
		}
		for n := range c.raw { // cut short anywhere, and with any byte wrong
			flReadShortcut(c.raw[:n], text)
			bad := append([]byte{}, c.raw...)
			bad[n] = 0xff
			flReadShortcut(bad, text)
		}
	}
}

// tripped is where everything is after a move that left a link.
func tripped(before map[string]string, from, to string) map[string]string {
	after := map[string]string{from: "@" + to}
	for k, v := range before {
		if flInside(k, from) {
			k = to + k[len(from):]
		}
		after[k] = v
	}
	return after
}

func TestMoveLinksStopsAndFailsSafely(t *testing.T) {
	flPause = time.Microsecond
	defer func() { flPause = 100 * time.Millisecond }()
	const from, to = `C:\Program Files\Game`, `D:\Games\Game`
	start := func() (*flFake, flPlan) {
		f := flStart(from+`\game.exe=run`, from+`\data\1.pak=one`, from+`\data\2.pak=two`, from+`\more=@E:\Extra`, from+`\void`, `D:\Games\Other\x=x`)
		l, _ := f.Look(context.Background(), from, func(string) string { return "" }, func(int) {})
		p, err := flPlanTrip(l, flTestGuard(), to, flThere{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return f, p
	}
	for name, spoil := range map[string]func(f *flFake, j *flJob){
		"a file in use":     func(f *flFake, _ *flJob) { f.fail = "2.pak" },
		"in use at the end": func(f *flFake, _ *flJob) { f.fail = to },
		"no link":           func(f *flFake, _ *flJob) { f.fail = "link " + from },
		"no room":           func(f *flFake, _ *flJob) { f.free = 5 },
		"stopped":           func(f *flFake, j *flJob) { f.after = j.stop },
		"stopped later": func(f *flFake, j *flJob) {
			f.after = func() {
				if f.key(to+flStage+`\data\1.pak`) != "" {
					j.stop()
				}
			}
		},
	} {
		f, p := start()
		before, folder, j := f.copy(), t.TempDir(), &flJob{}
		spoil(f, j)
		ctx, _ := j.begin(flStatus{})
		j.finish(ctx, j.run(ctx, f, p, folder, time.Now()))
		if st := j.status(); st.Done || st.Error == "" && !st.Canceled {
			t.Errorf("%s: %+v", name, st)
		} else if !reflect.DeepEqual(before, f.all) {
			t.Errorf("%s:\n%v\n%v", name, before, f.all)
		}
		if left, _, _ := flLast(folder); left != "" {
			t.Errorf("%s: there is something to undo", name)
		}
	}

	// A program changes, adds and removes files during the copy.
	f, p := start()
	want := f.copy()
	want[from+`\data\2.pak`], want[from+`\new\3`], want[from+`\new`] = "changed", "3", "/"
	delete(want, from+`\data\1.pak`)
	f.after = func() {
		if f.key(to+flStage+`\data\2.pak`) != "" && f.key(to+flStage+`\data\1.pak`) != "" {
			f.after = nil
			f.all[from+`\data\2.pak`], f.all[from+`\new\3`], f.all[from+`\new`] = "changed", "3", "/"
			delete(f.all, from+`\data\1.pak`)
		}
	}
	folder := t.TempDir()
	if st := flDo(t, f, folder, p, nil).status(); !st.Done || !reflect.DeepEqual(f.all, tripped(want, from, to)) {
		t.Fatalf("%+v %v", st, f.all)
	}
	// What was saved since comes back too.
	f.all[to+`\save`] = "level 9"
	want[from+`\save`] = "level 9"
	journal, head, n := flLast(folder)
	if n != 1 || head.Phase != flDoneTrip {
		t.Fatalf("%+v", head)
	}
	if st := flTakeBack(t, f, journal); !st.Done || !reflect.DeepEqual(f.all, want) {
		t.Fatalf("%+v\n%v\n%v", st, f.all, want)
	}
	if left, _, _ := flLast(folder); left != "" {
		t.Error("it can be undone twice")
	}
	// It never ends when a program keeps writing.
	f, p = start()
	n = 0
	f.after = func() {
		n++
		f.all[from+`\log`] = strings.Repeat("x", n)
	}
	if st := flDo(t, f, t.TempDir(), p, nil).status(); !strings.Contains(st.Error, "keeps changing") || f.key(to) != "" || f.key(to+flStage) != "" || f.all[from+`\data\1.pak`] != "one" {
		t.Fatalf("%+v %v", st, f.all)
	}
	// Somebody turned the link since.
	f, p = start()
	folder = t.TempDir()
	flDo(t, f, folder, p, nil)
	f.all[from] = `@E:\Else`
	after := f.copy()
	journal, _, _ = flLast(folder)
	if st := flTakeBack(t, f, journal); st.Done || !reflect.DeepEqual(after, f.all) {
		t.Fatalf("%+v", st)
	}
}

// TestMoveLinksSurviveAnEndAnywhere ends the program at every change of a move
// that leaves a link, of putting it back, and of finishing either: the folder
// must end up whole in one of the two places, with nothing left behind.
func TestMoveLinksSurviveAnEndAnywhere(t *testing.T) {
	const from = `C:\Program Files\Game`
	for _, to := range []string{`D:\Games\Game`, `C:\Games\Game`} {
		for _, back := range []bool{false, true} {
			ends := 0
			for left := 1; ; left++ {
				any := false
				for how := 0; how < 3; how++ {
					for again := 0; ; again++ {
						f, folder := flStart(from+`\a=1`, from+`\s\b=2`, from+`\s\l=@E:\x`, flParent(to)), t.TempDir()
						home := f.copy()
						away := tripped(home, from, to)
						try := func(c *flCrash, work func(flDisk, *flJob, context.Context) error) (ended bool, st flStatus) {
							j := &flJob{}
							ctx, _ := j.begin(flStatus{})
							defer func() {
								if r := recover(); r != nil {
									if _, ok := r.(flEnded); !ok {
										panic(r)
									}
									ended = true
								}
							}()
							j.finish(ctx, work(c, j, ctx))
							return false, j.status()
						}
						move := func(d flDisk, j *flJob, ctx context.Context) error {
							l, _ := f.Look(ctx, from, func(string) string { return "" }, func(int) {})
							p, err := flPlanTrip(l, flTestGuard(), to, flThere{}, nil)
							if err != nil {
								return err
							}
							return j.run(ctx, d, p, folder, flNow)
						}
						undo := func(d flDisk, j *flJob, ctx context.Context) error {
							journal, _, _ := flLast(folder)
							if journal == "" {
								return nil
							}
							return j.undo(ctx, d, journal)
						}
						if back {
							if _, st := try(&flCrash{f, 0, 0}, move); !st.Done {
								t.Fatalf("%+v", st)
							}
						}
						ended, st := try(&flCrash{f, left, how}, map[bool]func(flDisk, *flJob, context.Context) error{false: move, true: undo}[back])
						if !ended && !st.Done {
							t.Fatalf("%+v", st)
						}
						second := false
						if again > 0 {
							second, _ = try(&flCrash{f, (again + 2) / 3, (again - 1) % 3}, undo)
						}
						// Finish until nothing is unfinished.
						for n := 0; ; n++ {
							journal, head, _ := flLast(folder)
							if journal == "" || head.Phase == flDoneTrip && head.Of == "" {
								break
							}
							if _, st := try(&flCrash{f, 0, 0}, undo); !st.Done || n > 3 {
								t.Fatalf("%s %d/%d/%d: %+v\n%v", to, left, how, again, st, f.all)
							}
						}
						if !reflect.DeepEqual(f.all, home) && !reflect.DeepEqual(f.all, away) {
							t.Fatalf("%s back %t %d/%d/%d:\n%v", to, back, left, how, again, f.all)
						}
						any = any || ended
						ends++
						if again > 0 && !second && (again-1)%3 == 2 {
							break
						}
					}
				}
				if !any {
					break
				}
			}
			t.Logf("%s, back %t: ended in %d ways", to, back, ends)
		}
	}
}

func TestMoveWindowLinks(t *testing.T) {
	e := &mvFakeEngine{facts: ptTestFacts()}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.s.tabs.Pick(mvTabFiles)
	h := &m.s.files
	k := &h.links
	game := `C:\Program Files\Steam\steamapps\common\Harbor`
	items := []flItem{flFile("harbor.exe", 90*growMiB, 0), flFile("engine.dll", 20*growMiB, 0), {Path: "data", Dir: true}, flFile(`data\world.pak`, 48<<30, 0)}
	give := func(links []flFound) {
		t.Helper()
		m.until("the look to start", func() bool { return e.files.Running && e.files.Looking })
		st := flStatus{Looking: true, Done: true, Do: flMove, Links: links}
		if !e.ask.Links {
			st.Look = &flLook{Root: e.ask.Root, Items: items}
		}
		e.files = st
		m.until("the look", func() bool { return !h.st.Running })
	}
	ran := func(head flLine) {
		t.Helper()
		e.lastPath, e.last = "77", head
		e.files = flStatus{Done: true, Do: e.ran.Do, Of: len(e.ran.Steps), Steps: len(e.ran.Steps)}
		m.until("the end", func() bool { return !m.s.busy() })
	}

	// A program's folder gets a link without being asked.
	m.s.organize(flMove, game)
	give(nil)
	h.dest = `E:\Games`
	m.s.replan()
	m.shows("programs still find the folder", "1 folder, 48")
	if h.plan.Trip != flLeave || h.plan.To != `E:\Games\Harbor` {
		t.Fatalf("%+v", h.plan)
	}
	m.shot("10-move")
	k.stay = 1
	m.s.replan()
	m.shows("It belongs to Windows or to programs")
	k.stay = 0
	m.s.replan()
	m.press("Move")
	if e.ran == nil || e.ran.Trip != flLeave {
		t.Fatalf("%+v", e.ran)
	}
	m.shows("the folder stays where it is", "Stop")
	do := flMove
	trip := flLine{flStep: flStep{From: game, To: `E:\Games\Harbor`}, Do: &do, Root: game, Dest: `E:\Games`, Trip: flLeave, Phase: flDoneTrip}
	ran(trip)
	m.shows("a link in the old one leads there", "with a link", "Undo")
	m.shot("10-moved")

	// Ended halfway: nothing else starts before it is finished.
	for _, phase := range []string{flFilling, flCleaning} {
		e.last.Phase, e.undone = phase, ""
		h.last, h.lastDo, h.lastN = e.FilesLast()
		m.s.lookFiles()
		give(nil)
		m.shows("did not finish", "First bring the last move to an end")
		if m.shot("10-halfway-" + phase); !h.run.Disabled {
			t.Fatal("another change could start")
		}
		m.press(map[string]string{flFilling: "Remove the unfinished copy", flCleaning: "Finish"}[phase])
		if e.undone != "77" {
			t.Fatal(e.undone)
		}
		m.shows("Finishing the move")
		e.last.Phase = flDoneTrip
		e.files = flStatus{Done: true, Undoing: true}
		m.until("the end", func() bool { return !m.s.busy() })
		m.shows("Everything is in order again")
	}

	// A new link, with the kind that fits.
	e.spot = flSpot{Dir: true, Limited: true}
	m.s.linkTo(`E:\Photos`)
	m.shows("the folder it goes into")
	k.in = `C:\Users\Jim`
	m.s.replan()
	m.until("the two places", func() bool { return k.spotFor != "" })
	m.shows("Programs see the folder as if it were here", `C:\Users\Jim\Photos`, `will lead to E:\Photos`)
	m.shot("10-create")
	k.kind = flkSymbolic
	m.s.replan()
	m.shows("only makes this kind for administrators")
	m.shot("10-create-admin")
	k.kind = 0
	m.s.replan()
	m.press("Create")
	if e.ran.Do != flMakeLink || e.ran.Steps[0].Now.Kind != flkFolder {
		t.Fatalf("%+v", e.ran)
	}
	do2 := flMakeLink
	ran(flLine{Do: &do2, Root: `C:\Users\Jim`})
	m.shows("The link is made", "Link made in")

	// The links of a folder.
	links := []flFound{
		{At: `C:\Users\Jim\Harbor`, Link: flLink{Kind: flkFolder, To: `E:\Games\Harbor`, Dir: true}},
		{At: `C:\Users\Jim\Old photos`, Link: flLink{Kind: flkFolder, To: `D:\Old\Photos`, Dir: true}, State: flsBroken},
		{At: `C:\Users\Jim\Desktop\Notes.lnk`, Link: flLink{Kind: flkShortcut, To: `D:\Old\Notes.txt`}, State: flsBroken},
		{At: `C:\Users\Jim\Camera`, Link: flLink{Kind: flkSymbolic, To: `H:\Camera`, Dir: true}, State: flsAway},
		{At: `C:\Users\Jim\Office`, Link: flLink{Kind: flkSymbolic, To: `\\server\office`, Dir: true}, State: flsNetwork},
		{At: `C:\Users\Jim\My Documents`, Link: flLink{Kind: flkFolder, To: `C:\Users\Jim\Documents`, Dir: true}, Why: "Windows made it for old programs"},
	}
	k.way = flwLinks
	m.s.pickRoot(`C:\Users\Jim`)
	if give(links); !e.ask.Links {
		t.Fatal("not asked for links")
	}
	if n := len(h.links.found); n != 6 {
		t.Fatal(n)
	}
	h.list.OnSelect(links[5].At)
	m.shows("so it is left alone")
	h.list.OnSelect(links[0].At)
	m.s.render()
	m.shot("10-links")
	k.show = 1
	m.s.pickVerb(flvDrop)
	m.shows("Only the links go")
	if len(h.plan.without(h.off).Steps) != 0 || !h.run.Disabled {
		t.Fatal("ticked by itself")
	}
	h.list.Checked[links[1].At] = true
	h.list.OnChecked()
	m.shows("1 link")
	m.shot("10-remove")
	m.s.pickVerb(flvAim)
	if k.old != `D:\Old` {
		t.Fatal(k.old)
	}
	k.now = `E:\Kept`
	h.fields["aim now"].SetValue(k.now)
	m.s.replan()
	if m.shows("2 links"); h.plan.Steps[0].To != `E:\Kept\Photos` {
		t.Fatalf("%+v", h.plan.Steps)
	}
	m.shot("10-aim")
	m.press("Change")
	if e.ran.Do != flAimLinks || len(e.ran.Steps) != 2 {
		t.Fatalf("%+v", e.ran)
	}
	do3 := flAimLinks
	ran(flLine{Do: &do3, Root: `C:\Users\Jim`})
	m.shows("2 links changed", "Look again")

	// And a folder goes back to where its link is.
	k.do, k.show = flvLook, 0
	m.s.lookFiles()
	give(links)
	h.list.OnSelect(links[0].At)
	m.press("Move the folder back here…")
	give(nil)
	m.shows("Goes back to", links[0].At, "takes the place of the link")
	if h.plan.Trip != flReturn || h.plan.Root != `E:\Games\Harbor` || h.plan.To != links[0].At {
		t.Fatalf("%+v", h.plan)
	}
	m.shot("10-back")
	m.press("Move back")
	if e.ran.Trip != flReturn || e.ran.Was == nil {
		t.Fatalf("%+v", e.ran)
	}
	for name, size := range map[string]ui.Size{"10-small": {W: 800, H: 600}} {
		e.files = flStatus{Done: true}
		m.until("the end", func() bool { return !m.s.busy() })
		k.way = flwLinks
		m.s.pickRoot(`C:\Users\Jim`)
		give(links)
		m.u.Resize(size)
		m.u.Layout()
		nativeuitest.Render(t, m.u, size, name)
	}
}
