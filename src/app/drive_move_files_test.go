//go:build drivetoolkit

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ui "serverinventory/src/app/nativeui"
	"serverinventory/src/app/nativeui/nativeuitest"
)

var flNow = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

func flFile(path string, bytes int64, days int) flItem {
	return flItem{Path: path, Bytes: bytes, When: flNow.AddDate(0, 0, -days)}
}

func flMoves(p flPlan) string {
	var out []string
	for _, s := range p.Steps {
		out = append(out, strings.TrimPrefix(s.From, p.Root+`\`)+" > "+strings.TrimPrefix(s.To, p.Root+`\`))
	}
	return strings.Join(out, ", ")
}

func flTestGuard() flGuard {
	return flGuard{Drive: "C", Folders: []string{`C:\Windows`, `C:\Program Files`, `C:\ProgramData`}, Profile: `C:\Users`}
}

func TestMoveFilesProtectsWindows(t *testing.T) {
	g := flTestGuard()
	for place, free := range map[string]bool{
		`C:\`: false, `D:\`: false, `C:\Windows`: false, `c:\windows\Temp\x`: false, `C:\Windows Photos`: true, `C:\Program Files\App`: false,
		`C:\Users`: false, `C:\Users\Jim`: false, `C:\Users\Jim\Documents`: false, `C:\Users\Jim\Documents\Old`: true, `C:\Users\Jim\Projects`: true,
		`C:\Users\Jim\AppData\Local\App`: false, `D:\System Volume Information`: false, `D:\Data`: true, `D:\Code\.git\refs`: false,
	} {
		if why := g.fixed(place); free != (why == "") {
			t.Errorf("%s: %q", place, why)
		}
	}
	if g.loose(`C:\`) == "" || g.loose(`D:\`) != "" || g.loose(`C:\Users\Jim\Downloads`) != "" {
		t.Error("loose files")
	}
	for _, f := range []func(flLook) error{
		func(l flLook) error { _, err := flPlanSort(l, g, flByKind); return err },
		func(l flLook) error {
			_, err := flPlanRename(l, g, flRule{Changes: []flChange{{Do: flcAdd, Text: "x"}}}, nil, flNow)
			return err
		},
	} {
		if f(flLook{Root: `C:\Windows\System32`}) == nil || f(flLook{Root: `D:\App`, Items: []flItem{flFile("app.exe", 1, 0), flFile("core.dll", 1, 0)}}) == nil {
			t.Error("a program's files would be changed")
		}
	}
}

func TestMoveFilesPlansAMove(t *testing.T) {
	g := flTestGuard()
	l := flLook{Root: `C:\Users\Jim\Videos\Trips`, Items: []flItem{{Path: "2019", Dir: true}, flFile(`2019\a.mp4`, 100, 900), flFile("b.jpg", 10, 5),
		{Path: "link", Dir: true, Why: "It is a link to another place"}, {Path: "desktop.ini", Bytes: 1, Hidden: true}}}
	p, err := flPlanMove(l, g, `E:\Media`, flThere{}, nil, flNow)
	if err != nil || len(p.Steps) != 3 || p.Bytes != 111 || p.Steps[0].To != `E:\Media\Trips\2019\a.mp4` || len(p.Skips) != 1 {
		t.Fatalf("%v %+v", err, p)
	}
	if !reflect.DeepEqual(p.Folders, []string{`E:\Media\Trips`, `E:\Media\Trips\2019`}) || !reflect.DeepEqual(p.Old, []string{l.Root + `\2019`, l.Root}) {
		t.Fatalf("%v %v", p.Folders, p.Old)
	}
	if p, err = flPlanMove(l, g, `C:\Media`, flThere{Together: true}, nil, flNow); err != nil || len(p.Steps) != 1 || !p.Steps[0].Dir || p.Steps[0].To != `C:\Media\Trips` {
		t.Fatalf("on the same drive the folder itself moves: %v %+v", err, p)
	}
	if p, err = flPlanMove(l, g, `E:\Media`, flThere{Exists: true}, &spFilter{Age: 5}, flNow); err != nil || flMoves(p) != `2019\a.mp4 > E:\Media\Trips\2019\a.mp4` || len(p.Folders)+len(p.Old) != 0 {
		t.Fatalf("%v %+v", err, p)
	}
	if p, _ = flPlanMove(l, g, `E:\Media`, flThere{}, &spFilter{Text: "*.jpg"}, flNow); flMoves(p) != `b.jpg > E:\Media\Trips\b.jpg` {
		t.Fatalf("%+v", p)
	}
	for name, dest := range map[string]string{"into itself": l.Root + `\2019`, "where it is": `C:\Users\Jim\Videos`, "into Windows": `C:\Windows\Media`} {
		if _, err := flPlanMove(l, g, dest, flThere{}, nil, flNow); err == nil {
			t.Error(name)
		}
	}
	if _, err := flPlanMove(l, g, `E:\Media`, flThere{Exists: true}, nil, flNow); err == nil {
		t.Error("two folders would be mixed")
	}
}

func TestMoveFilesPlansSorting(t *testing.T) {
	l := flLook{Root: `D:\Mess`, Items: []flItem{flFile("a.jpg", 5*growMiB, 1), flFile("b.PDF", 200*growMiB, 400), flFile("noending", 3*growGiB, 1),
		flFile(".profile", 1, 1), {Path: "PDF", Dir: true}, flFile(`PDF\b.pdf`, 1, 1), {Path: "hidden.txt", Hidden: true}, flFile("Under 1 MB", 2, 0)}}
	for by, want := range map[int]string{
		flByEnding: `a.jpg > JPG\a.jpg, noending > No ending\noending, .profile > No ending\.profile, Under 1 MB > No ending\Under 1 MB`,
		flByYear:   `a.jpg > 2026\a.jpg, b.PDF > 2025\b.PDF, noending > 2026\noending, .profile > 2026\.profile, Under 1 MB > 2026\Under 1 MB`,
		flBySize:   `a.jpg > 1 to 100 MB\a.jpg, b.PDF > 100 MB to 1 GB\b.PDF, noending > Over 1 GB\noending`,
	} {
		p, err := flPlanSort(l, flTestGuard(), by)
		if err != nil || flMoves(p) != want {
			t.Errorf("%s: %v %s %+v", flByNames[by], err, flMoves(p), p.Skips)
		}
	}
	if m := flFolderFor(l.Items[0], flByMonth); m != `2026\2026-12` {
		t.Error(m)
	}
}

func TestMoveFilesPlansNames(t *testing.T) {
	l := flLook{Root: `D:\P`, Items: []flItem{flFile("IMG_10.jpg", 1, 0), flFile("IMG_2.jpg", 1, 0), flFile("img_x.JPG", 1, 0), {Path: "s", Dir: true}, flFile(`s\IMG_1.jpg`, 1, 0)}}
	plan := func(l flLook, r flRule) flPlan {
		t.Helper()
		p, err := flPlanRename(l, flTestGuard(), r, nil, flNow)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	trip := []flChange{{Do: flcName, Text: "Trip"}, {Do: flcNumber, Where: flBehind, Start: 1}}
	if got := flMoves(plan(l, flRule{Changes: trip})); got != "IMG_2.jpg > Trip 001.jpg, IMG_10.jpg > Trip 002.jpg, img_x.JPG > Trip 003.JPG" {
		t.Error(got)
	}
	if got := flMoves(plan(l, flRule{Changes: []flChange{{Do: flcReplace, Find: "img_", Text: "Trip "}, {Do: flcAdd, Where: flBehind, Text: "!"}}, Deep: true})); got != `s\IMG_1.jpg > s\Trip 1!.jpg, IMG_2.jpg > Trip 2!.jpg, IMG_10.jpg > Trip 10!.jpg, img_x.JPG > Trip x!.JPG` {
		t.Error(got)
	}
	// 1 becomes 2 only after 2 has become 3.
	chain := flLook{Root: `D:\P`, Items: []flItem{flFile("a.txt", 1, 0), flFile("aa.txt", 1, 0), flFile("aaa.txt", 1, 0)}}
	if got := flMoves(plan(chain, flRule{Changes: []flChange{{Do: flcAdd, Where: flBehind, Text: "a"}}})); got != "aaa.txt > aaaa.txt, aa.txt > aaa.txt, a.txt > aa.txt" {
		t.Error(got)
	}
	for name, r := range map[string]flRule{"one name for all": {Changes: []flChange{{Do: flcReplace, Find: "10", Text: "2"}}}, "bad sign": {Changes: []flChange{{Do: flcAdd, Text: "a:b"}}}} {
		p := plan(flLook{Root: `D:\P`, Items: []flItem{flFile("IMG_10.jpg", 1, 0), flFile("IMG_2.jpg", 1, 0)}}, r)
		if len(p.Skips) == 0 {
			t.Errorf("%s: %+v", name, p)
		}
		for _, s := range p.Steps {
			if strings.Contains(s.To, "a:b") {
				t.Error(s)
			}
		}
	}
	if p := plan(l, flRule{Changes: []flChange{{Do: flcReplace, Find: "IMG_10", Text: "Img_10"}}}); flMoves(p) != "IMG_10.jpg > Img_10.jpg" {
		t.Errorf("only upper and lower case: %+v", p)
	}
	for name, good := range map[string]bool{"a.txt": true, "con.txt": false, "COM1": false, "comet.txt": true, "a.": false, "a?.txt": false, ".txt": false, strings.Repeat("x", 256): false, "ünit 日本.txt": true} {
		if why := flBadName(name, false); good != (why == "") {
			t.Errorf("%s: %q", name, why)
		}
	}
}

func TestMoveFilesFindsEmptyFoldersAndTwins(t *testing.T) {
	l := flLook{Root: `D:\X`, Items: []flItem{{Path: "a", Dir: true}, {Path: `a\b`, Dir: true}, {Path: "c", Dir: true}, {Path: `c\d`, Dir: true}, flFile(`c\f`, 1, 0),
		{Path: "shut", Dir: true, Why: "Windows does not allow reading it"}, {Path: "h", Dir: true}, {Path: `h\desktop.ini`, Hidden: true}}}
	p, err := flPlanEmpty(l, flTestGuard())
	if err != nil || flMoves(p) != `a\b > , c\d > , a > ` {
		t.Fatalf("%v %s", err, flMoves(p))
	}
	users := flLook{Root: `C:\Users\Jim`, Items: []flItem{{Path: "Saved Games", Dir: true}, {Path: "Stuff", Dir: true}}}
	if p, _ = flPlanEmpty(users, flTestGuard()); flMoves(p) != "Stuff > " {
		t.Fatalf("Windows' own empty folders stay: %s", flMoves(p))
	}
	one, two := flFile("one", 9, 0), flFile("two", 9, 0)
	one.ID, two.ID = 5, 5
	if g := flSameSize([]flItem{one, two, flFile("x", 0, 0), flFile("y", 0, 0), flFile("z", 7, 0), flFile("w", 7, 0)}, 8); len(g) != 0 {
		t.Fatalf("%+v", g)
	}
	group := []flGroup{{9, []flItem{flFile(`deep\folder\a`, 9, 30), flFile("new", 9, 1), flFile("bb", 9, 5)}}}
	for keep, want := range []string{`deep\folder\a`, "new", "bb"} {
		p := flPlanTwins(`D:\X`, group, keep)
		if len(p.Steps) != 2 || p.Steps[0].Same != `D:\X\`+want || p.Bytes != 18 || !strings.HasPrefix(p.Steps[0].To, `D:\X\`+flAside+`\`) {
			t.Errorf("%s: %+v", flKeepNames[keep], p)
		}
	}
}

// flFake is a computer with two drives in memory: a path holds a file's
// content, or "/" for a folder.
type flFake struct {
	all   map[string]string
	fail  string // no step may touch a path with this in it
	free  int64
	after func() // called after each change
	loose bool   // the drive has not confirmed the last copies
}

func (f *flFake) key(p string) string {
	for k := range f.all {
		if strings.EqualFold(k, p) {
			return k
		}
	}
	return ""
}

func (f *flFake) under(p string) (out []string) {
	for k := range f.all {
		if !strings.EqualFold(k, p) && flInside(k, p) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func (f *flFake) did() error {
	if f.after != nil {
		f.after()
	}
	return nil
}

func (f *flFake) Look(_ context.Context, root string, closed func(string) string, count func(int)) (flLook, error) {
	l := flLook{Root: root}
	for _, k := range f.under(root) {
		i := flItem{Path: k[len(root)+1:], Dir: f.all[k] == "/", When: flNow}
		if l, _ := f.ReadLink(k); l != nil {
			i.Dir, i.Why = l.Dir, flWhyLink
		} else if !i.Dir {
			i.Bytes = int64(len(f.all[k]))
			for _, c := range f.all[k] {
				i.Write = i.Write*31 + int64(c)
			}
		}
		if closed(k) == "" {
			l.Items = append(l.Items, i)
		}
	}
	count(len(l.Items))
	return l, nil
}
func (f *flFake) Guard() flGuard             { return flTestGuard() }
func (f *flFake) Together(a, b string) bool  { return a[0] == b[0] }
func (f *flFake) Lanes(...string) int        { return 1 }
func (f *flFake) Free(string) (int64, error) { return f.free, nil }
func (f *flFake) Exists(p string) bool       { return len(p) <= 3 || f.key(p) != "" }
func (f *flFake) refuse(p ...string) error {
	if f.fail != "" && strings.Contains(strings.Join(p, " "), f.fail) {
		return errors.New("A program is using it")
	}
	return nil
}
func (f *flFake) Rename(from, to string) error {
	if err := f.refuse(from, to); err != nil {
		return err
	}
	k := f.key(from)
	if k == "" || !f.Exists(flParent(to)) {
		return os.ErrNotExist
	}
	if e := f.key(to); e != "" && e != k {
		return os.ErrExist
	}
	if from[0] != to[0] {
		panic("not the same drive")
	}
	for _, u := range append(f.under(k), k) {
		v := f.all[u]
		delete(f.all, u)
		f.all[to+u[len(k):]] = v
	}
	return f.did()
}
func (f *flFake) Across(_ context.Context, from, to string, count func(int64)) error {
	if err := f.refuse(from, to); err != nil {
		return err
	}
	k := f.key(from)
	if k == "" || !f.Exists(flParent(to)) {
		return os.ErrNotExist
	}
	if f.key(to) != "" {
		return os.ErrExist
	}
	f.all[to] = f.all[k]
	delete(f.all, k)
	count(2 * int64(len(f.all[to])))
	return f.did()
}
func (f *flFake) Twin(_ context.Context, a, b string, count func(int64)) (bool, error) {
	count(int64(len(f.all[a])))
	return f.key(b) != "" && f.all[f.key(a)] == f.all[f.key(b)], nil
}
func (f *flFake) Head(p string, most int) ([]byte, error) {
	c := f.all[f.key(p)]
	if len(c) > most {
		c = c[:most]
	}
	return []byte(c), nil
}
func (f *flFake) Hash(_ context.Context, p string, most int64, count func(int64)) (string, error) {
	c := f.all[f.key(p)]
	if most > 0 && int64(len(c)) > most {
		c = c[:most]
	}
	count(int64(len(c)))
	return c, nil
}
func (f *flFake) Drop(_ context.Context, copied, original string) error {
	if k := f.key(copied); k != "" {
		if f.all[k] != f.all[f.key(original)] {
			return errors.New("There is a new file in its old place")
		}
		delete(f.all, k)
	}
	return nil
}
func (f *flFake) MakeDir(p string) error {
	if f.key(p) != "" {
		return os.ErrExist
	}
	if !f.Exists(flParent(p)) {
		return os.ErrNotExist
	}
	f.all[p] = "/"
	return nil
}
func (f *flFake) RemoveDir(p string) error {
	k := f.key(p)
	if k == "" || len(f.under(k)) > 0 {
		return errors.New("There is something in it now")
	}
	delete(f.all, k)
	return f.did()
}

func (f *flFake) ReadLink(p string) (*flLink, error) {
	if c := f.all[f.key(p)]; strings.HasPrefix(c, "@") {
		return &flLink{Kind: flkFolder, To: c[1:], Dir: true}, nil
	}
	return nil, nil
}
func (f *flFake) Relink(at string, was, now *flLink) error {
	if err := f.refuse("link " + at); err != nil {
		return err
	}
	cur, _ := f.ReadLink(at)
	if f.key(at) != "" && cur != nil && now != nil && cur.same(now) || f.key(at) == "" && was != nil && now == nil {
		return nil
	}
	if k := f.key(at); k != "" && cur == nil || !cur.same(was) {
		return errors.New("It is no longer the link it was")
	}
	delete(f.all, f.key(at))
	if now != nil {
		if !f.Exists(flParent(at)) {
			return os.ErrNotExist
		}
		f.all[at] = "@" + now.To
	}
	return f.did()
}
func (f *flFake) Links(context.Context, string, func(int)) ([]flFound, error) { return nil, nil }
func (f *flFake) Carry(_ context.Context, from, to string, count func(int64)) error {
	if err := f.refuse(from, to); err != nil {
		return err
	}
	if f.key(from) == "" || !f.Exists(flParent(to)) {
		return os.ErrNotExist
	}
	if f.key(to) != "" {
		return os.ErrExist
	}
	f.all[to] = f.all[f.key(from)]
	count(2 * int64(len(f.all[to])))
	f.loose = true
	return f.did()
}
func (f *flFake) Settle(string) error        { f.loose = false; return f.did() }
func (f *flFake) Mirror(_, to string) error  { return f.MakeDir(to) }
func (f *flFake) Dress(string, string) error { return nil }
func (f *flFake) Delete(p string) error {
	k := f.key(p)
	if k == "" || strings.HasPrefix(f.all[k], "@") || f.all[k] == "/" {
		return os.ErrNotExist
	}
	if f.loose && strings.Contains(k, flAway) {
		return errors.New("an original would go before its copy lasts")
	}
	delete(f.all, k)
	return f.did()
}

func flStart(all ...string) *flFake {
	f := &flFake{all: map[string]string{}, free: growGiB}
	for _, a := range all {
		path, content, file := strings.Cut(a, "=")
		if !file {
			content = "/"
		}
		f.all[path] = content
		for p := flParent(path); len(p) > 3; p = flParent(p) {
			f.all[p] = "/"
		}
	}
	return f
}

func (f *flFake) copy() map[string]string {
	out := map[string]string{}
	for k, v := range f.all {
		out[k] = v
	}
	return out
}

// flDo carries a plan out and gives the job back.
func flDo(t *testing.T, f *flFake, folder string, p flPlan, err error) *flJob {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	j := &flJob{}
	ctx, err := j.begin(flStatus{Do: p.Do})
	if err != nil {
		t.Fatal(err)
	}
	if f.after == nil {
		defer func() { f.after = nil }()
	}
	j.finish(ctx, j.run(ctx, f, p, folder, time.Now()))
	return j
}

func flTakeBack(t *testing.T, f *flFake, journal string) flStatus {
	t.Helper()
	j := &flJob{}
	ctx, _ := j.begin(flStatus{Undoing: true})
	j.finish(ctx, j.undo(ctx, f, journal))
	return j.status()
}

func TestMoveFilesEveryToolCanBeUndone(t *testing.T) {
	big := strings.Repeat("x", flHead+5)
	start := func() *flFake {
		return flStart(`D:\M\a.jpg=AA`, `D:\M\b.txt=B`, `D:\M\s\c.jpg=AA`, `D:\M\s\deep\d.bin=`+big+"1", `D:\M\e.bin=`+big+"2", `D:\M\f.bin=`+big+"1", `D:\M\void\inner`, `E:\Old\z=Z`)
	}
	look := func(f *flFake, do int) flStatus {
		j := &flJob{}
		ctx, _ := j.begin(flStatus{Looking: true})
		j.finish(ctx, j.look(ctx, f, flAsk{Root: `D:\M`, Do: do, Whole: true}))
		return j.status()
	}
	g := flTestGuard()
	for name, plan := range map[string]func(f *flFake) (flPlan, error){
		"move across": func(f *flFake) (flPlan, error) {
			return flPlanMove(*look(f, flMove).Look, g, `E:\Media\New`, flThere{}, nil, flNow)
		},
		"move here": func(f *flFake) (flPlan, error) {
			return flPlanMove(*look(f, flMove).Look, g, `D:\Other`, flThere{Together: true}, nil, flNow)
		},
		"move some": func(f *flFake) (flPlan, error) {
			return flPlanMove(*look(f, flMove).Look, g, `E:\Media`, flThere{}, &spFilter{Text: "*.jpg"}, flNow)
		},
		"sort": func(f *flFake) (flPlan, error) { return flPlanSort(*look(f, flSort).Look, g, flByKind) },
		"rename": func(f *flFake) (flPlan, error) {
			return flPlanRename(*look(f, flRename).Look, g, flRule{Changes: []flChange{{Do: flcName, Text: "N"}, {Do: flcNumber, Where: flBehind, Start: 1}}, Deep: true, What: flBoth}, nil, flNow)
		},
		"empty": func(f *flFake) (flPlan, error) { return flPlanEmpty(*look(f, flEmpty).Look, g) },
		"twins": func(f *flFake) (flPlan, error) {
			st := look(f, flTwins)
			if len(st.Groups) != 2 || st.Bytes != st.OfBytes || st.Error != "" {
				t.Errorf("%+v", st)
			}
			return flPlanTwins(`D:\M`, st.Groups, flKeepShortest), nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, folder := start(), t.TempDir()
			before := f.copy()
			p, err := plan(f)
			st := flDo(t, f, folder, p, err).status()
			if !st.Done || len(st.Failed) != 0 || st.Steps != len(p.Steps) || len(p.Steps) == 0 {
				t.Fatalf("%+v", st)
			}
			for _, s := range p.Steps {
				for _, later := range p.Steps { // a folder it lies in got a new name too
					if later.Dir && later.To != "" && s.To != later.To && flInside(s.To, later.From) {
						s.To = later.To + s.To[len(later.From):]
					}
				}
				if f.key(s.From) != "" && !strings.EqualFold(s.From, s.To) || s.To != "" && f.key(s.To) == "" {
					t.Errorf("not done: %+v", s)
				}
			}
			for _, d := range p.Old {
				if f.key(d) != "" {
					t.Errorf("%s is left", d)
				}
			}
			// No content is ever lost.
			count := func(m map[string]string) (out []string) {
				for _, v := range m {
					if v != "/" {
						out = append(out, v)
					}
				}
				sort.Strings(out)
				return out
			}
			if !reflect.DeepEqual(count(before), count(f.all)) {
				t.Error("a file is gone")
			}
			journal, head, steps := flLast(folder)
			if journal != st.Journal || *head.Do != p.Do || steps < len(p.Steps) {
				t.Fatalf("%s %+v %d", journal, head, steps)
			}
			if back := flTakeBack(t, f, journal); !back.Done || len(back.Failed) != 0 {
				t.Fatalf("%+v", back)
			}
			if !reflect.DeepEqual(before, f.all) {
				t.Errorf("after undoing:\n%v\nbefore:\n%v", f.all, before)
			}
			if journal, _, _ = flLast(folder); journal != "" {
				t.Error("it can be undone twice")
			}
		})
	}
}

func TestMoveFilesStopsAndFailsSafely(t *testing.T) {
	make3 := func() (*flFake, flPlan) {
		f := flStart(`D:\M\1.a=1`, `D:\M\2.b=2`, `D:\M\3.c=3`, `E:\q=q`)
		l, _ := f.Look(context.Background(), `D:\M`, func(string) string { return "" }, func(int) {})
		p, err := flPlanMove(l, flTestGuard(), `E:\N`, flThere{}, nil, flNow)
		if err != nil {
			t.Fatal(err)
		}
		return f, p
	}
	folder := t.TempDir()
	f, p := make3()
	f.fail = "2.b"
	st := flDo(t, f, folder, p, nil).status()
	if !st.Done || len(st.Failed) != 1 || f.all[`D:\M\2.b`] != "2" || f.all[`E:\N\M\3.c`] != "3" || f.key(`D:\M`) == "" {
		t.Fatalf("%+v %v", st, f.all)
	}

	f, p = make3()
	before := f.copy()
	f.free = 100
	if st := flDo(t, f, t.TempDir(), p, nil).status(); st.Error == "" || !reflect.DeepEqual(before, f.all) {
		t.Fatalf("without room: %+v", st)
	}

	// Stopped after the first file, and undone from there.
	f, p = make3()
	folder = t.TempDir()
	j := &flJob{}
	ctx, _ := j.begin(flStatus{})
	f.after = j.stop
	j.finish(ctx, j.run(ctx, f, p, folder, time.Now()))
	f.after = nil
	if st := j.status(); !st.Canceled || st.Steps != 1 || st.Error != "" {
		t.Fatalf("%+v", st)
	}
	// A program that was ended leaves half a line.
	journal, _, _ := flLast(folder)
	if o, err := os.OpenFile(journal, os.O_APPEND|os.O_WRONLY, 0); err == nil {
		fmt.Fprint(o, `{"from":"D:\\M\\2`)
		o.Close()
	}
	// What changed since stays: a new file in the old place, one that is gone.
	if st := flTakeBack(t, f, journal); !st.Done || !reflect.DeepEqual(before, f.all) {
		t.Fatalf("%+v %v", st, f.all)
	}
	f, p = make3()
	flDo(t, f, folder, p, nil)
	f.all[`D:\M`], f.all[`D:\M\1.a`] = "/", "new"
	delete(f.all, `E:\N\M\2.b`)
	journal, _, _ = flLast(folder)
	if st := flTakeBack(t, f, journal); len(st.Failed) != 2 || f.all[`D:\M\1.a`] != "new" || f.all[`E:\N\M\1.a`] != "1" || f.all[`D:\M\3.c`] != "3" {
		t.Fatalf("%+v %v", st, f.all)
	}
	if again, _, _ := flLast(folder); again != journal {
		t.Error("the rest cannot be undone anymore")
	}

	// One that changed after the look is not set aside.
	f = flStart(`D:\M\a=same`, `D:\M\b=same`)
	twins := flPlanTwins(`D:\M`, []flGroup{{4, []flItem{flFile("a", 4, 0), flFile("b", 4, 0)}}}, flKeepOldest)
	f.all[`D:\M\b`] = "else"
	if st := flDo(t, f, t.TempDir(), twins, nil).status(); len(st.Failed) != 1 || f.all[`D:\M\b`] != "else" {
		t.Fatalf("%+v", st)
	}
	for i := 0; i < flMostJournals+3; i++ {
		n, err := flOpenJournal(folder, p, flNow.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		n.f.Close()
	}
	if all, _ := filepath.Glob(filepath.Join(folder, "*")); len(all) != flMostJournals {
		t.Errorf("%d records kept", len(all))
	}
}

func TestMoveWindowOrganize(t *testing.T) {
	e := &mvFakeEngine{facts: ptTestFacts()}
	m := mvUI(t, e)
	m.until("the drive list", func() bool { return m.s.facts != nil })
	m.s.tabs.Pick(mvTabFiles)
	h := &m.s.files
	m.shows("No folder chosen yet", "Browse…")
	m.shot("9-start")

	root := `C:\Users\Jim\Videos\Trips`
	items := []flItem{{Path: "2019", Dir: true}}
	for i, n := range []string{"Beach.mp4", "Birthday.mp4", "Drone over the lake.mov", "Garden.jpg", "Invoice.pdf", "Notes.txt", "Ski trip.mp4", "Song.mp3", `2019\Wedding.mp4`, `2019\Old house.mp4`} {
		items = append(items, flFile(n, int64(i*i+1)*137*growMiB, 40*i*i))
		items[len(items)-1].When = time.Now().AddDate(0, 0, -40*i*i)
	}
	items = append(items, flItem{Path: "Shared", Dir: true, Why: "It is a link to another place"})
	give := func(groups []flGroup) {
		t.Helper()
		m.until("the look to start", func() bool { return e.files.Running && e.files.Looking })
		e.files = flStatus{Looking: true, Done: true, Do: e.ask.Do, Look: &flLook{Root: e.ask.Root, Items: items}, Groups: groups}
		m.until("the look", func() bool { return !h.st.Running })
	}
	pick := func(i int) { h.do, h.st = i, flStatus{}; m.s.lookFiles() }

	m.s.organize(flMove, root) // as from the Space page
	m.shows("Looking at the files. Nothing is changed.")
	if !e.ask.Whole || e.ask.Root != root {
		t.Fatalf("%+v", e.ask)
	}
	give(nil)
	m.shows("Choose the new place")
	e.picks = []string{`E:\Media`}
	m.press("Browse…")
	m.until("the new place", func() bool { return h.dest != "" })
	m.shows("read back from the new drive and compared", "1 item cannot be moved", "10 files", "This can be undone.")
	m.shot("9-move")
	m.link("Add to favorites")
	var kept []string
	if m.s.shell.Prefs.get(flPrefFolders, &kept); len(kept) != 1 || kept[0] != root {
		t.Fatal(kept)
	}
	h.some = true
	h.filter = spFilter{Text: "*.mp4", Age: 5}
	m.s.lookFiles()
	give(nil)
	if e.ask.Whole {
		t.Fatal("only some files, but asked for all")
	}
	m.link("Save filter")
	var filters []flSaved
	if m.s.shell.Prefs.get(flPrefFilters, &filters); len(filters) != 1 || filters[0].name() != `"*.mp4", 2 to 5 years ago` {
		t.Fatalf("%+v", filters)
	}
	m.shot("9-filter")

	pick(flSort)
	give(nil)
	m.shows("8 files")
	m.shot("9-sort")
	h.list.Checked["0"] = false
	h.list.OnChecked()
	m.shows("7 files")
	m.press("Sort")
	if e.ran == nil || len(e.ran.Steps) != 7 || e.ran.Do != flSort {
		t.Fatalf("%+v", e.ran)
	}
	if !m.s.busy() || mvInstallBlock(e, "") == nil {
		t.Fatal("other work could start meanwhile")
	}
	m.shows("Working on "+root, "Stop")
	m.shot("9-running")
	do := flSort
	e.lastPath, e.last = "1234567", flLine{Do: &do, Root: root, At: "2026-12-24T05:00:00Z"}
	e.files = flStatus{Done: true, Do: flSort, Of: 7, Steps: 7}
	m.until("the end", func() bool { return !m.s.busy() })
	m.shows("Finished. 7 files sorted into folders.", "Last change: Sort into folders", "Undo")
	m.shot("9-done")
	m.press("Undo")
	if e.undone != "1234567" {
		t.Fatal(e.undone)
	}
	e.lastPath, e.files = "", flStatus{Done: true, Undoing: true}
	m.until("the undo", func() bool { return !m.s.busy() })
	m.shows("Undone.")

	pick(flRename)
	give(nil)
	m.shows("No name changes")
	h.rule.Changes = []flChange{m.s.newChange(flcName), m.s.newChange(flcNumber)}
	h.rule.Changes[0].Text = "Trip"
	m.s.replan()
	m.shows("8 new names")
	if got := h.names.RowText(root + `\Beach.mp4`); !strings.Contains(got, "Trip 001.mp4") {
		t.Fatal(got)
	}
	m.shot("9-rename")
	// What is not ticked keeps its name; the others close the gap.
	list := h.names
	list.Checked[root+`\Beach.mp4`] = false
	list.OnChecked()
	if m.shows("7 new names"); !strings.Contains(list.RowText(root+`\Beach.mp4`), "Stays as it is") || h.names != list || flBase(h.plan.Steps[0].To) != "Trip 001.mp4" {
		t.Fatalf("%+v", h.plan.Steps[0])
	}
	h.rule.What, h.rule.Deep, h.rule.Twice = flBoth, true, true
	h.rule.Changes = []flChange{m.s.newChange(flcReplace), m.s.newChange(flcCase), m.s.newChange(flcDate)}
	h.rule.Changes[0].Find, h.rule.Changes[0].Text = "the ", "a "
	m.s.renames()
	m.shows("Shortcuts and programs that point to a renamed folder")
	m.link("Save")
	var sets [][]flChange
	if m.s.shell.Prefs.get(flPrefNames, &sets); len(sets) != 1 || flSummary(sets[0]) != `Replace "the ", upper and lower case, date` || sets[0][2].Start != 1 {
		t.Fatalf("%+v", sets)
	}
	m.shot("9-rename-both")
	// Photos are asked for their date once, and only when it is needed.
	h.rule.Changes[2].Date = flShot
	m.s.renames()
	give(nil)
	if e.ask.Taken != flTakenAll || !h.off[root+`\Beach.mp4`] {
		t.Fatalf("%+v", e.ask)
	}
	h.why = true
	m.s.render()
	if !strings.Contains(h.list.RowText("0"), flNoPhotoDate) {
		t.Fatal(h.list.RowText("0"))
	}
	h.why = false
	h.rule.Changes[2].Date = 0
	m.s.renames()
	if h.st.Running {
		t.Fatal("listed again without need")
	}
	h.rule.Changes[0].Find, h.rule.Changes[0].Pattern = "(", true
	m.s.renames()
	m.shows("The pattern ( cannot be read")
	h.rule.Changes = nil
	for i := range flcNames {
		h.rule.Changes = append(h.rule.Changes, m.s.newChange(i))
	}
	m.s.renames()
	for name, size := range map[string]ui.Size{"9-rename-all": {W: 980, H: 1800}, "9-rename-small": {W: 800, H: 600}} {
		m.u.Resize(size)
		m.u.Layout()
		nativeuitest.Render(t, m.u, size, name)
	}
	m.u.Resize(ui.Size{W: 980, H: 720})
	pick(flTwins)
	give([]flGroup{{900 * growMiB, []flItem{items[1], items[9]}}})
	m.shows("Nothing is deleted", "1 file, 137 MB")
	m.shot("9-twins")
	pick(flEmpty)
	give(nil)
	m.shows("There are no empty folders")

	// A look that fails, and one for a folder Windows needs.
	e.files = flStatus{}
	m.s.pickRoot(`C:\Windows`)
	give(nil)
	h.do = flSort
	m.s.replan()
	m.shows("It belongs to Windows or to programs")
}

// flCrash ends the program at one of its changes: before it, after it, or
// with a copied file in both places.
type flCrash struct {
	*flFake
	left, how int
}

type flEnded struct{}

func (c *flCrash) end(do func() error, half func()) error {
	c.left--
	if c.left != 0 {
		return do()
	}
	if c.how == 1 {
		_ = do()
	} else if c.how == 2 && half != nil {
		half()
	}
	panic(flEnded{})
}
func (c *flCrash) Rename(a, b string) error {
	return c.end(func() error { return c.flFake.Rename(a, b) }, nil)
}
func (c *flCrash) Across(ctx context.Context, a, b string, count func(int64)) error {
	return c.end(func() error { return c.flFake.Across(ctx, a, b, count) }, func() {
		if k := c.key(a); k != "" && c.key(b) == "" && c.Exists(flParent(b)) {
			c.all[b] = c.all[k]
		}
	})
}
func (c *flCrash) MakeDir(p string) error {
	return c.end(func() error { return c.flFake.MakeDir(p) }, nil)
}
func (c *flCrash) RemoveDir(p string) error {
	return c.end(func() error { return c.flFake.RemoveDir(p) }, nil)
}
func (c *flCrash) Relink(at string, was, now *flLink) error {
	return c.end(func() error { return c.flFake.Relink(at, was, now) }, func() {
		if was != nil && now != nil {
			_ = c.flFake.Relink(at, was, nil)
		}
	})
}
func (c *flCrash) Carry(ctx context.Context, a, b string, count func(int64)) error {
	return c.end(func() error { return c.flFake.Carry(ctx, a, b, count) }, nil)
}
func (c *flCrash) Settle(p string) error {
	return c.end(func() error { return c.flFake.Settle(p) }, nil)
}
func (c *flCrash) Mirror(a, b string) error {
	return c.end(func() error { return c.flFake.Mirror(a, b) }, nil)
}
func (c *flCrash) Delete(p string) error {
	return c.end(func() error { return c.flFake.Delete(p) }, nil)
}
func (c *flCrash) Drop(ctx context.Context, a, b string) error {
	return c.end(func() error { return c.flFake.Drop(ctx, a, b) }, nil)
}

// TestMoveFilesSurviveAnEndAnywhere ends the program at every single change
// of a tool, and again at every change of the undo: no content may ever be
// missing, and the undo must bring back exactly what was there.
func TestMoveFilesSurviveAnEndAnywhere(t *testing.T) {
	start := []string{`D:\S\2.txt=two`, `D:\S\3.txt=three`, `D:\S\4.txt=four`, `D:\S\in\5.txt=five`, `D:\S\in\same.txt=two`, `D:\S\void`}
	plans := map[string]func(l flLook) (flPlan, error){
		"another drive": func(l flLook) (flPlan, error) {
			return flPlanMove(l, flTestGuard(), `E:\`, flThere{}, nil, flNow)
		},
		"same drive": func(l flLook) (flPlan, error) {
			return flPlanMove(l, flTestGuard(), `D:\To\There`, flThere{Together: true}, nil, flNow)
		},
		"sort": func(l flLook) (flPlan, error) { return flPlanSort(l, flTestGuard(), flByMonth) },
		"rename": func(l flLook) (flPlan, error) {
			return flPlanRename(l, flTestGuard(), flRule{Changes: []flChange{{Do: flcNumber, Where: flInstead, Start: 1}}, Deep: true, What: flBoth}, nil, flNow)
		},
		"empty": func(l flLook) (flPlan, error) { return flPlanEmpty(l, flTestGuard()) },
		"links": func(l flLook) (flPlan, error) {
			p := flPlan{Do: flAimLinks, Root: l.Root}
			for at, to := range map[string]string{`D:\S\l1`: `E:\x`, `D:\S\l2`: ""} {
				s := flStep{From: at, Was: &flLink{Kind: flkFolder, To: `D:\old`, Dir: true}}
				if to != "" {
					s.Now = &flLink{Kind: flkFolder, To: to, Dir: true}
				}
				p.add(s)
			}
			p.add(flStep{From: `D:\S\l3`, Now: &flLink{Kind: flkFolder, To: `D:\new`, Dir: true}})
			return p, nil
		},
	}
	for name, make := range plans {
		ends := 0
		for left := 1; ; left++ {
			any := false
			for how := 0; how < 3; how++ {
				for again := 0; ; again++ { // 0: the undo is not ended
					f := flStart(start...)
					if name == "links" {
						f = flStart(append(start, `D:\S\l1=@D:\old`, `D:\S\l2=@D:\old`)...)
					}
					before, folder := f.copy(), t.TempDir()
					want := map[string]int{}
					for _, v := range before {
						if v != "/" && v[0] != '@' {
							want[v]++
						}
					}
					whole := func(when string) {
						have := map[string]int{}
						for _, v := range f.all {
							have[v]++
						}
						for v, n := range want {
							if have[v] < n {
								t.Fatalf("%s, %s %d/%d/%d: %q is lost", name, when, left, how, again, v)
							}
						}
					}
					try := func(c *flCrash, work func(d flDisk, j *flJob, ctx context.Context) error) (ended bool, st flStatus) {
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
					l, _ := f.Look(context.Background(), `D:\S`, func(string) string { return "" }, func(int) {})
					p, err := make(l)
					if err != nil || len(p.Steps) == 0 {
						t.Fatal(name, err)
					}
					ended, st := try(&flCrash{f, left, how}, func(d flDisk, j *flJob, ctx context.Context) error {
						return j.run(ctx, d, p, folder, flNow)
					})
					if !ended && (!st.Done || len(st.Failed) > 0) {
						t.Fatalf("%s: %+v", name, st)
					}
					whole("run")
					undo := func(c *flCrash) (bool, flStatus) {
						journal, _, _ := flLast(folder)
						if journal == "" {
							return false, flStatus{Done: true}
						}
						return try(c, func(d flDisk, j *flJob, ctx context.Context) error { return j.undo(ctx, d, journal) })
					}
					second := false
					if again > 0 {
						second, _ = undo(&flCrash{f, (again + 2) / 3, (again - 1) % 3})
						whole("undo")
					}
					if _, st := undo(&flCrash{f, 0, 0}); !st.Done || len(st.Failed) > 0 {
						t.Fatalf("%s %d/%d/%d: %+v", name, left, how, again, st)
					}
					whole("end")
					if after := f.copy(); !reflect.DeepEqual(before, after) {
						t.Fatalf("%s %d/%d/%d:\n%v\n%v", name, left, how, again, before, after)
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
		t.Logf("%s: ended in %d ways", name, ends)
	}
}

func TestMoveAFewAtATime(t *testing.T) {
	for _, lanes := range []int{1, 5} {
		var done atomic.Int64
		if err := flAtOnce(context.Background(), lanes, 100, func(context.Context, int) error { done.Add(1); return nil }); err != nil || done.Load() != 100 {
			t.Fatal(lanes, done.Load(), err)
		}
		// The first that fails ends the rest, and its own words are kept.
		var busy atomic.Int64
		err := flAtOnce(context.Background(), lanes, 1000, func(ctx context.Context, i int) error {
			busy.Add(1)
			defer busy.Add(-1)
			if i == 3 {
				return errors.New("full")
			}
			if lanes > 1 && i > 3 {
				<-ctx.Done()
			}
			return ctx.Err()
		})
		if err == nil || err.Error() != "full" || busy.Load() != 0 {
			t.Fatal(lanes, err, busy.Load())
		}
		ctx, stop := context.WithCancel(context.Background())
		stop()
		if err := flAtOnce(ctx, lanes, 5, func(context.Context, int) error { return nil }); !errors.Is(err, context.Canceled) {
			t.Fatal(lanes, err)
		}
	}
}
